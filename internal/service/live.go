package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"jamline/internal/engine"
	"jamline/internal/store"
)

// liveBout is a bout's write model for one transaction: the engine hydrated from the newest row of the bounded
// bout_clock_snapshots ring (never from the event log), the instant its box timers were last settled at, and the
// timeouts rows the engine does not keep as a list.
type liveBout struct {
	game     *engine.Game
	seq      int64
	atMs     int64
	lastTs   int64
	timeouts []store.Timeout
}

var errBoutStateMissing = errors.New("bout has no engine state row")

func loadRules(bout store.Bout) (engine.Ruleset, error) {
	// Starting from the defaults gives bouts stored before a field existed that field's standard value.
	rules := engine.StandardFlatTrackRules()
	err := json.Unmarshal([]byte(bout.RulesetJSON), &rules)
	return rules, err
}

// loadBout hydrates the engine from the latest state row: O(bout state) per command however long the bout has run.
func loadBout(ctx context.Context, tx store.Tx, bout store.Bout) (*liveBout, error) {
	rules, err := loadRules(bout)
	if err != nil {
		return nil, err
	}
	snap, err := tx.LatestClockSnapshot(ctx, bout.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", errBoutStateMissing, bout.ID)
	}
	if err != nil {
		return nil, err
	}
	game, err := engine.UnmarshalSnapshot(rules, []byte(snap.EngineJSON))
	if err != nil {
		return nil, err
	}
	lastTs, err := tx.LatestEventMs(ctx, bout.ID)
	if err != nil {
		return nil, err
	}
	return &liveBout{game: game, seq: snap.Seq, atMs: snap.AtMs, lastTs: lastTs}, nil
}

// withTimeouts loads the timeouts rows a clock command may extend, amend, or undo.
func (l *liveBout) withTimeouts(ctx context.Context, tx store.Tx, boutID string) error {
	var err error
	l.timeouts, err = tx.Timeouts(ctx, boutID)
	return err
}

// apply runs one command against the hydrated engine and keeps the timeouts rows in step with it.
func (l *liveBout) apply(eventID string, cmd Command) (createdIDs, error) {
	beforeUndo := l.game.UndoableTransitions()
	beforeSt := l.game.State()
	ids, err := applyToGame(l.game, cmd)
	if err != nil {
		return ids, err
	}
	l.atMs = cmd.AtMs
	l.syncTimeouts(eventID, cmd, beforeSt, beforeUndo)
	return ids, nil
}

func (l *liveBout) syncTimeouts(eventID string, cmd Command, beforeSt engine.GameState, beforeUndo []engine.Transition) {
	st := l.game.State()
	switch cmd.Type {
	case "start_official_timeout", "start_team_timeout", "start_official_review", "use_official_review_as_timeout":
		owner := "official"
		if st.TimeoutTeam != 0 {
			owner = "team_" + teamID(st.TimeoutTeam)
		}
		l.timeouts = append(l.timeouts, store.Timeout{
			ID: eventID, Period: st.Period, Jam: st.Jam, OwnerType: owner,
			IsReview: st.TimeoutKind == engine.TimeoutOfficialReview || st.TimeoutKind == engine.TimeoutReviewAsTimeout,
		})
	case "set_official_review_retained":
		for i := len(l.timeouts) - 1; i >= 0; i-- {
			if l.timeouts[i].IsReview && l.timeouts[i].OwnerType == "team_"+cmd.Team {
				l.timeouts[i].ReviewRetained = boolArg(cmd.Value)
				break
			}
		}
	case "clock_undo":
		l.undoTimeoutSideEffect(beforeSt, st, beforeUndo)
	}
}

func (l *liveBout) undoTimeoutSideEffect(beforeSt, afterSt engine.GameState, beforeUndo []engine.Transition) {
	if len(beforeUndo) == 0 {
		return
	}
	switch beforeUndo[0] {
	case engine.TransitionStartTimeout:
		// UndoableTransitions is newest-first; undoing a timeout start removes the row that start created.
		if len(l.timeouts) > 0 {
			l.timeouts = l.timeouts[:len(l.timeouts)-1]
		}
	case engine.TransitionRetainOfficialReview:
		for i, side := range []engine.TeamSide{engine.Home, engine.Away} {
			if beforeSt.Teams[i].ReviewRetained && !afterSt.Teams[i].ReviewRetained {
				l.clearRetainedReview(side)
			}
		}
	}
}

func (l *liveBout) clearRetainedReview(side engine.TeamSide) {
	owner := "team_" + teamID(side)
	for i := len(l.timeouts) - 1; i >= 0; i-- {
		if l.timeouts[i].IsReview && l.timeouts[i].OwnerType == owner && l.timeouts[i].ReviewRetained {
			l.timeouts[i].ReviewRetained = false
			break
		}
	}
}

// clockSnapshotsKept bounds the state ring; older rows are pruned in the same transaction.
const clockSnapshotsKept = 5

// persist appends the next state row and prunes the ring. Every command on a bout claims the same next sequence, so
// concurrent commits serialize on it and the loser re-runs against the winner's state instead of overwriting it.
func (l *liveBout) persist(ctx context.Context, tx store.Tx, boutID string, p projection) error {
	engineJSON, err := l.game.MarshalSnapshot()
	if err != nil {
		return err
	}
	clocks, err := json.Marshal(p.clocks)
	if err != nil {
		return err
	}
	st := l.game.State()
	jamState, err := json.Marshal(map[string]any{"phase": st.Phase, "period": st.Period, "jam": st.Jam, "undoable": l.game.UndoableTransitions()})
	if err != nil {
		return err
	}
	l.seq++
	if err := tx.InsertClockSnapshot(ctx, boutID, store.ClockSnapshot{
		Seq: l.seq, ClocksJSON: string(clocks), JamStateJSON: string(jamState), EngineJSON: string(engineJSON), AtMs: l.atMs,
	}); err != nil {
		return err
	}
	return tx.PruneClockSnapshots(ctx, boutID, l.seq-clockSnapshotsKept)
}
