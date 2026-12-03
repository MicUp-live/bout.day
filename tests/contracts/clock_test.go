package contracts

import (
	"encoding/json"
	"testing"

	"jamline/internal/engine"
)

func TestScoreboardOperatorPausesAndResumesJamClock(t *testing.T) {
	clock := engine.ClockAnchor{BaseMs: 120_000, MaxMs: 120_000, CountDown: true}
	clock = clock.StartAt(10_000)
	clock = clock.StopAt(35_000)
	if clock.Running || clock.ComputeDisplayMs(50_000) != 95_000 {
		t.Fatalf("paused jam clock should hold at 95 seconds, got %+v", clock)
	}
	clock = clock.StartAt(50_000)
	if got := clock.ComputeDisplayMs(55_000); got != 90_000 {
		t.Fatalf("resumed jam clock = %d ms, want 90000", got)
	}
	if got := clock.ComputeDisplayMs(150_000); got != 0 {
		t.Fatalf("expired jam clock = %d ms, want 0", got)
	}
}

func TestSpectatorJoinsWithOnlyTheCurrentClockAnchor(t *testing.T) {
	lineup := engine.ClockAnchor{MaxMs: 30_000}.StartAt(45_000)
	encoded, err := json.Marshal(lineup)
	if err != nil {
		t.Fatal(err)
	}
	var received engine.ClockAnchor
	if err := json.Unmarshal(encoded, &received); err != nil {
		t.Fatal(err)
	}
	if got := received.ComputeDisplayMs(52_000); got != 7_000 {
		t.Fatalf("lineup at join = %d ms, want 7000", got)
	}
	if got := received.ComputeDisplayMs(80_000); got != 30_000 {
		t.Fatalf("lineup after cap = %d ms, want 30000", got)
	}
}
