package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"jamline/internal/engine"
	"jamline/internal/store"
)

type liveBout struct {
	game   *engine.Game
	seq    int64
	atMs   int64
	lastTs int64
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

const clockSnapshotsKept = 5

// persist appends the next state row and prunes the ring. Every command on a bout claims the same next sequence, so
// concurrent commits serialize on it and the loser re-runs against the winner's state instead of overwriting it.
func (l *liveBout) persist(ctx context.Context, tx store.Tx, boutID string) error {
	engineJSON, err := l.game.MarshalSnapshot()
	if err != nil {
		return err
	}
	st := l.game.State()
	clocks, err := json.Marshal(snapshotClocks(st))
	if err != nil {
		return err
	}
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

func snapshotClocks(st engine.GameState) []store.Clock {
	clocks := []store.Clock{
		clockRow("period", st.PeriodClock), clockRow("jam", st.JamClock),
		clockRow("lineup", st.LineupClock), clockRow("timeout", st.TimeoutClock),
	}
	if st.Phase == engine.PhaseBetweenPeriods {
		clocks = append(clocks, clockRow("intermission", st.IntermissionClock))
	}
	return clocks
}

func clockRow(kind string, c engine.ClockAnchor) store.Clock {
	return store.Clock{Type: kind, Running: c.Running, BaseMs: c.BaseMs, StartedAtServerMs: c.StartedAtServerMs, MaxMs: c.MaxMs, CountDown: c.CountDown}
}
