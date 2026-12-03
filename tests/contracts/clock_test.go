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
}
