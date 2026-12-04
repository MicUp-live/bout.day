package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"jamline/internal/engine"
	"jamline/internal/store"
)

// snapshotEvery bounds replay to this many events past the newest checkpoint on every write and read.
const snapshotEvery = 25

type replayed struct {
	game     *engine.Game
	lastSeq  int64
	lastAtMs int64
}

type replayWindow struct {
	// maxSnapshotSeq picks the newest checkpoint at or before it; toSeq stops the replay.
	maxSnapshotSeq, toSeq int64
	visit                 func(store.Event, Command, createdIDs, *engine.Game)
}

func replayBout(ctx context.Context, tx store.Tx, bout store.Bout, visit func(store.Event, Command, createdIDs, *engine.Game)) (replayed, error) {
	return replayRange(ctx, tx, bout, replayWindow{maxSnapshotSeq: math.MaxInt64, toSeq: math.MaxInt64, visit: visit})
}

// replayRange rebuilds the engine from the newest usable checkpoint plus the events after it. The checkpoint's own event is
// read but not re-applied, so the caller still learns the timestamp the last projection was written at.
func replayRange(ctx context.Context, tx store.Tx, bout store.Bout, w replayWindow) (replayed, error) {
	var rules engine.Ruleset
	if err := json.Unmarshal([]byte(bout.RulesetJSON), &rules); err != nil {
		return replayed{}, err
	}
	var r replayed
	fromSeq := int64(1)
	snap, found, err := tx.LatestSnapshot(ctx, bout.ID, w.maxSnapshotSeq)
	if err != nil {
		return replayed{}, err
	}
	if found {
		game, err := engine.UnmarshalSnapshot(rules, []byte(snap.EngineJSON))
		if err == nil {
			r.game, r.lastSeq, fromSeq = game, snap.Seq, snap.Seq
		} else {
			// A checkpoint from an older engine version is only a cache; the event log stays authoritative.
			slog.WarnContext(ctx, "ignoring unusable engine checkpoint", "bout_id", bout.ID, "seq", snap.Seq, "error", err)
		}
	}
	if r.game == nil {
		if r.game, err = engine.NewGame(rules); err != nil {
			return replayed{}, err
		}
	}
	events, err := tx.Events(ctx, bout.ID, fromSeq, w.toSeq)
	if err != nil {
		return replayed{}, err
	}
	for _, e := range events {
		var past Command
		if err := json.Unmarshal([]byte(e.PayloadJSON), &past); err != nil {
			return replayed{}, fmt.Errorf("decode event %d: %w", e.Seq, err)
		}
		r.lastAtMs = past.AtMs
		if e.Seq <= r.lastSeq {
			continue
		}
		ids, err := applyToGame(r.game, past)
		if err != nil {
			return replayed{}, fmt.Errorf("replay event %d: %w", e.Seq, err)
		}
		r.lastSeq = e.Seq
		if w.visit != nil {
			w.visit(e, past, ids, r.game)
		}
	}
	if found && r.lastSeq < snap.Seq {
		return replayed{}, errors.New("checkpoint is ahead of the event log")
	}
	return r, nil
}

func saveSnapshot(ctx context.Context, tx store.Tx, boutID string, seq int64, game *engine.Game, p projection) error {
	engineJSON, err := game.MarshalSnapshot()
	if err != nil {
		return err
	}
	clocks, err := json.Marshal(p.clocks)
	if err != nil {
		return err
	}
	return tx.InsertSnapshot(ctx, boutID, store.Snapshot{Seq: seq, ClocksJSON: string(clocks), EngineJSON: string(engineJSON)})
}
