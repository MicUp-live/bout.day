package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

func newGame(t *testing.T, rules engine.Ruleset) *engine.Game {
	t.Helper()
	game, err := engine.NewGame(rules)
	if err != nil {
		t.Fatal(err)
	}
	return game
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refuses(t *testing.T, game *engine.Game, want error, command func() error) {
	t.Helper()
	before, undo := game.State(), game.UndoableTransitions()
	if err := command(); !errors.Is(err, want) || game.State() != before || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("the command should be refused with %v and no trace, got %v and %+v", want, err, game.State())
	}
}

// playJams runs ten-second jams separated by the standard lineup and returns the earliest next start time.
func playJams(t *testing.T, game *engine.Game, count int, startMs int64) int64 {
	t.Helper()
	for range count {
		must(t, game.StartJam(startMs))
		must(t, game.EndJam(startMs+10_000))
		startMs += 40_000
	}
	return startMs
}

func shortPeriodRules() engine.Ruleset {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	return rules
}

// endRegulation plays one jam per period that outlasts the period clock and returns the regulation end time.
func endRegulation(t *testing.T, game *engine.Game) int64 {
	t.Helper()
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	must(t, game.StartJam(100_000))
	must(t, game.EndJam(170_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.PeriodClock.ComputeDisplayMs(170_000) != 0 {
		t.Fatalf("regulation should be over, got %+v", state)
	}
	return 170_000
}

func injuryRules() engine.Ruleset {
	rules := engine.StandardFlatTrackRules()
	rules.InjuryContinuation = true
	return rules
}

func lastPeriodRules(periodMs int64) engine.Ruleset {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = periodMs
	return rules
}

func refusesAdditionalJam(t *testing.T, game *engine.Game, nowMs int64) {
	t.Helper()
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartAdditionalJam(nowMs) })
}

func recordScoringTrip(t *testing.T, game *engine.Game, jam engine.JamID, team engine.TeamSide, points int) {
	t.Helper()
	must(t, game.AdvanceTrip(jam, team, 1))
	must(t, game.SetTripScore(jam, team, 2, engine.TripScore{BeforeStarPass: points}))
}

func scorecard(t *testing.T, game *engine.Game, jam engine.JamID, team engine.TeamSide) engine.TeamJamScore {
	t.Helper()
	score, ok := game.TeamJamScore(jam, team)
	if !ok {
		t.Fatalf("no scorecard for %+v %v", jam, team)
	}
	return score
}

func startOvertimeJam(t *testing.T, game *engine.Game) engine.JamID {
	t.Helper()
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartJam(ended+60_000))
	return engine.JamID{Period: 2, Number: 2}
}

// afterOneJam returns a game in the lineup after a ten-second jam that ended at 11s.
func afterOneJam(t *testing.T, rules engine.Ruleset) *engine.Game {
	t.Helper()
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	return game
}
