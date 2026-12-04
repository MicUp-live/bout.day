package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"jamline/internal/engine"
	"jamline/internal/store"
)

type replayed struct {
	game     *engine.Game
	lastAtMs int64
	lastTs   int64
	timeouts []store.Timeout
}

func loadRules(bout store.Bout) (engine.Ruleset, error) {
	var rules engine.Ruleset
	err := json.Unmarshal([]byte(bout.RulesetJSON), &rules)
	return rules, err
}

// replayBout rebuilds the engine from the whole event log in (created_at_ms, event_id) order. Stations write disjoint
// domains without a shared sequence counter, so two commits can land in a different order than either writer saw; a
// command that no longer applies on replay is skipped and logged instead of bricking the bout, and the log keeps it.
func replayBout(ctx context.Context, tx store.Tx, bout store.Bout) (*replayed, error) {
	rules, err := loadRules(bout)
	if err != nil {
		return nil, err
	}
	game, err := engine.NewGame(rules)
	if err != nil {
		return nil, err
	}
	r := &replayed{game: game}
	events, err := tx.Events(ctx, bout.ID)
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		var past Command
		if err := json.Unmarshal([]byte(e.PayloadJSON), &past); err != nil {
			return nil, fmt.Errorf("decode event %s: %w", e.EventID, err)
		}
		past.AtMs = max(past.AtMs, r.game.LastCommandMs())
		if _, err := r.apply(e, past); err != nil {
			slog.WarnContext(ctx, "skipping event that no longer applies on replay", "bout_id", bout.ID, "event_id", e.EventID,
				"type", past.Type, "error", err)
		}
	}
	return r, nil
}

// apply runs one command and keeps the timeouts projection, which the engine does not retain as a list, in step with it.
func (r *replayed) apply(e store.Event, cmd Command) (createdIDs, error) {
	beforeUndo := r.game.UndoableTransitions()
	ids, err := applyToGame(r.game, cmd)
	if err != nil {
		return ids, err
	}
	r.lastAtMs = cmd.AtMs
	r.lastTs = max(r.lastTs, e.CreatedAtMs)
	st := r.game.State()
	switch cmd.Type {
	case "start_official_timeout", "start_team_timeout", "start_official_review", "use_official_review_as_timeout":
		owner := "official"
		if st.TimeoutTeam != 0 {
			owner = "team_" + teamID(st.TimeoutTeam)
		}
		to := store.Timeout{
			ID: e.EventID, Period: st.Period, Jam: st.Jam, OwnerType: owner,
			IsReview: st.TimeoutKind == engine.TimeoutOfficialReview || st.TimeoutKind == engine.TimeoutReviewAsTimeout,
		}
		if cmd.Type == "use_official_review_as_timeout" && len(r.timeouts) > 0 && r.timeouts[len(r.timeouts)-1].OwnerType == owner {
			to.ID = r.timeouts[len(r.timeouts)-1].ID
			r.timeouts[len(r.timeouts)-1] = to
		} else {
			r.timeouts = append(r.timeouts, to)
		}
	case "set_official_review_retained":
		for i := len(r.timeouts) - 1; i >= 0; i-- {
			if r.timeouts[i].IsReview && r.timeouts[i].OwnerType == "team_"+cmd.Team {
				r.timeouts[i].ReviewRetained = boolArg(cmd.Value)
				break
			}
		}
	case "clock_undo":
		if len(beforeUndo) > 0 && beforeUndo[0] == engine.TransitionStartTimeout && len(r.timeouts) > 0 {
			r.timeouts = r.timeouts[:len(r.timeouts)-1]
		}
	}
	return ids, nil
}
