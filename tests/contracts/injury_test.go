package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testStartJam_injuryContiunuation. CRG calls the timeout during the jam; WFTDA 1.3 allows timeouts only between jams, so officials end the jam first. CRG advances the trip when lead is set; JamLine scorekeepers advance trips explicitly.
func TestScoreboardOperatorStartsAnInjuryContinuationJam(t *testing.T) {
	game := newGame(t, injuryRules())
	next := playJams(t, game, 6, 1_000)
	injured := engine.JamID{Period: 1, Number: 7}
	must(t, game.StartJam(next))
	must(t, game.SetLead(injured, engine.Home, true))
	must(t, game.AdvanceTrip(injured, engine.Home, 1))
	must(t, game.AdvanceTrip(injured, engine.Home, 2))
	must(t, game.EndJam(next+35_000))
	must(t, game.StartOfficialTimeout(next+36_000))
	must(t, game.SetInjuryContinuationUpcoming(next+37_000, true))
	must(t, game.EndOfficialTimeout(next+60_000))
	must(t, game.StartJam(next+70_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 8 || !state.PeriodClock.Running || state.InjuryContinuationUpcoming ||
		!state.JamClock.Running || state.JamClock.MaxMs != 85_000 || state.JamClock.ComputeDisplayMs(next+70_000) != 85_000 {
		t.Fatalf("unexpected continuation jam: %+v", state)
	}
	continued := engine.JamID{Period: 1, Number: 8}
	home, _ := game.TeamJamScore(continued, engine.Home)
	away, _ := game.TeamJamScore(continued, engine.Away)
	if !home.Lead || home.FirstTrip != 4 || len(home.Trips) != 4 || away.Lead || away.FirstTrip != 1 || len(away.Trips) != 1 {
		t.Fatalf("lead and trip numbers should carry into the continuation, got home %+v away %+v", home, away)
	}
	if err := game.SetTripScore(continued, engine.Home, 3, engine.TripScore{BeforeStarPass: 4}); !errors.Is(err, engine.ErrInvalidTrip) {
		t.Fatalf("trips from the injured jam belong to its own scorecard, got %v", err)
	}
	must(t, game.SetTripScore(continued, engine.Home, 4, engine.TripScore{BeforeStarPass: 4}))
	must(t, game.EndJam(next+80_000))
	must(t, game.StartJam(next+110_000))
	if state := game.State(); state.JamClock.MaxMs != 120_000 {
		t.Fatalf("the jam after the continuation should get full time, got %+v", state)
	}
}

func TestScoreboardOperatorCannotFlagContinuationWhenTheRulesetForbidsIt(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	if err := game.SetInjuryContinuationUpcoming(next, true); !errors.Is(err, engine.ErrInjuryContinuationDisabled) {
		t.Fatalf("continuation should be a ruleset override, got %v", err)
	}
	enabled := newGame(t, injuryRules())
	if err := enabled.SetInjuryContinuationUpcoming(1_000, true); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("continuation needs an injured jam to continue, got %v", err)
	}
	must(t, enabled.StartJam(1_000))
	if err := enabled.SetInjuryContinuationUpcoming(2_000, true); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("continuation is flagged after the injured jam ends, got %v", err)
	}
}

// Mirrors CRG ScoreBoard's extend-the-period path: a continuation after the period clock expired stays in that period.
func TestScoreboardOperatorContinuesAnInjuryJamAfterThePeriodClockExpires(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(65_000))
	must(t, game.SetInjuryContinuationUpcoming(66_000, true))
	must(t, game.StartJam(95_000))
	state := game.State()
	if state.Period != 1 || state.Jam != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || state.JamClock.MaxMs != 56_000 {
		t.Fatalf("unexpected continuation after period expiry: %+v", state)
	}
	must(t, game.EndJam(100_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("the period should close again after the continuation, got %+v", state)
	}
	must(t, game.StartJam(130_000))
	if state := game.State(); state.Period != 2 || state.Jam != 1 {
		t.Fatalf("the next jam should open the second period, got %+v", state)
	}
}

// Mirrors CRG ScoreBoard JamImpl.start: continuing an overtime jam keeps overtime scoring.
func TestScoreboardOperatorContinuesAnInjuredOvertimeJam(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartJam(ended+60_000))
	must(t, game.SetTripScore(engine.JamID{Period: 2, Number: 2}, engine.Home, 1, engine.TripScore{BeforeStarPass: 2}))
	must(t, game.EndJam(ended+80_000))
	must(t, game.SetInjuryContinuationUpcoming(ended+81_000, true))
	must(t, game.StartJam(ended+110_000))
	state := game.State()
	home, _ := game.TeamJamScore(engine.JamID{Period: 2, Number: 3}, engine.Home)
	if !state.InOvertime || state.Period != 2 || state.JamClock.MaxMs != 100_000 || !home.ImmediateScoring || home.FirstTrip != 2 {
		t.Fatalf("unexpected overtime continuation: %+v %+v", state, home)
	}
}

func TestScoreboardOperatorWaitsOutTheGapBeforeAContinuationAfterThePeriodExpires(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(55_000))
	must(t, game.SetInjuryContinuationUpcoming(56_000, true))
	lineup, undo := game.State(), game.UndoableTransitions()
	if err := game.StartJam(70_000); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != lineup || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("a start refused for the minimum gap must not close the period, got %v and %+v", err, game.State())
	}
	must(t, game.StartJam(85_000))
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.PeriodClock.BaseMs != 0 || state.JamClock.MaxMs != 66_000 {
		t.Fatalf("the continuation should still start in the expired period, got %+v", state)
	}
}

func TestInjuryContinuationPreservesLostAndStarPassAndGuardsEmptyClock(t *testing.T) {
	game := newGame(t, injuryRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam1, engine.Home, true))
	must(t, game.AdvanceTrip(jam1, engine.Home, 1))
	must(t, game.RecordStarPass(jam1, engine.Home, 2))
	must(t, game.AdvanceTrip(jam1, engine.Away, 1)) // Away leaves initial trip without lead -> Lost=true
	must(t, game.EndJam(31_000))
	must(t, game.SetInjuryContinuationUpcoming(32_000, true))
	// Stale timestamp rejection (ENG-E01).
	if err := game.SetInjuryContinuationUpcoming(31_500, false); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale SetInjuryContinuationUpcoming should fail, got %v", err)
	}
	must(t, game.StartJam(65_000))
	jam2 := engine.JamID{Period: 1, Number: 2}
	home, away := scorecard(t, game, jam2, engine.Home), scorecard(t, game, jam2, engine.Away)
	if !home.Lead || !home.Lost || home.DisplayLead() || home.StarPassTrip != 2 {
		t.Fatalf("continuation must preserve Lead, Lost, and StarPassTrip, got %+v", home)
	}
	if !away.Lost {
		t.Fatalf("continuation must preserve Away Lost eligibility, got %+v", away)
	}
	if err := game.ClearStarPass(jam2, engine.Home); !errors.Is(err, engine.ErrInvalidTrip) {
		t.Fatalf("cannot clear an inherited star pass from the injured jam, got %v", err)
	}
	if err := game.RecordStarPass(jam2, engine.Home, 3); !errors.Is(err, engine.ErrStarAlreadyPassed) {
		t.Fatalf("cannot pass the star a second time in continuation, got %v", err)
	}

	// Reject continuation when JamClock ran full 2:00 (JamClock.BaseMs == 0) (ENG-E06).
	full := newGame(t, injuryRules())
	must(t, full.StartJam(1_000))
	must(t, full.EndJam(121_000))
	refuses(t, full, engine.ErrInvalidTransition, func() error { return full.SetInjuryContinuationUpcoming(122_000, true) })
}
