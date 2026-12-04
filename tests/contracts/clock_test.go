package contracts

import (
	"encoding/json"
	"testing"

	"jamline/internal/engine"
)

func TestSpectatorJoinsWithOnlyTheCurrentClockAnchor(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(45_000); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(game.State().LineupClock)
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

	countdown := engine.ClockAnchor{Running: true, BaseMs: 60_000, StartedAtServerMs: 10_000, MaxMs: 60_000, CountDown: true}
	if got := countdown.ComputeDisplayMs(9_000); got != 60_000 {
		t.Fatalf("countdown before start = %d ms, want 60000", got)
	}
	if got := countdown.ComputeDisplayMs(25_000); got != 45_000 {
		t.Fatalf("countdown elapsed = %d ms, want 45000", got)
	}
	if got := countdown.ComputeDisplayMs(90_000); got != 0 {
		t.Fatalf("countdown past zero = %d ms, want 0", got)
	}
}
