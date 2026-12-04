package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard TeamJamImplTests.testNoLostInOvertime. CRG ignores the write; JamLine refuses it like SetLead.
func TestScorekeeperCannotMarkLostLeadInOvertime(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	jam := startOvertimeJam(t, game)
	if err := game.SetLost(jam, engine.Home, true); !errors.Is(err, engine.ErrNoLeadInImmediateScoring) {
		t.Fatalf("overtime has no lead to lose, got %v", err)
	}
	must(t, game.SetLost(jam, engine.Home, false))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	if home := scorecard(t, game, jam, engine.Home); home.Lost {
		t.Fatalf("leaving the first overtime trip should not cost eligibility, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testLostOnEligibleEndOfInitial. CRG sets Lost on Team ADD_TRIP; JamLine sets it on AdvanceTrip.
func TestJammerLosesEligibilityLeavingTheInitialTripWithoutLead(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	if home := scorecard(t, game, jam, engine.Home); !home.Lost {
		t.Fatalf("the jammer should be ineligible for lead, got %+v", home)
	}
	must(t, game.SetLead(jam, engine.Away, true))
	must(t, game.AdvanceTrip(jam, engine.Away, 1))
	if away := scorecard(t, game, jam, engine.Away); away.Lost || !away.DisplayLead() {
		t.Fatalf("the lead jammer keeps lead when leaving the initial trip, got %+v", away)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testNoLostOnIneligibleEndOfInitial.
func TestJammerKeepsEligibilityWhenTheOtherTeamHasLead(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Away, true))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	if home := scorecard(t, game, jam, engine.Home); home.Lost {
		t.Fatalf("the other team already has lead, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testDisplayLead.
func TestScoreboardShowsLeadUntilItIsLost(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	if home := scorecard(t, game, jam, engine.Home); home.Lead || home.Lost || home.DisplayLead() {
		t.Fatalf("a new jam has no lead, got %+v", home)
	}
	for range 2 {
		must(t, game.SetLead(jam, engine.Home, true))
		if home := scorecard(t, game, jam, engine.Home); !home.DisplayLead() {
			t.Fatalf("lead should show, got %+v", home)
		}
	}
	must(t, game.SetLost(jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); !home.Lead || home.DisplayLead() {
		t.Fatalf("lost lead should keep Lead but hide it, got %+v", home)
	}
	must(t, game.SetLost(jam, engine.Home, false))
	if home := scorecard(t, game, jam, engine.Home); !home.DisplayLead() {
		t.Fatalf("lead should show again, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testCalloffAndInjuryUnsetEachOther.
func TestCalloffAndInjuryUnsetEachOther(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff || home.Injury {
		t.Fatalf("stopping the jam with lead should record a call-off, got %+v", home)
	}
	must(t, game.SetInjury(17_000, jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); !home.Injury || home.Calloff {
		t.Fatalf("injury should replace the call-off, got %+v", home)
	}
	must(t, game.SetCalloff(18_000, jam, engine.Home, true))
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if !home.Calloff || home.Injury || away.Injury {
		t.Fatalf("the call-off should replace the injury, got home %+v away %+v", home, away)
	}
	must(t, game.SetScoresheetInjury(19_000, jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff || !home.Injury {
		t.Fatalf("the scoresheet can show both, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testNoCalloffOnInj. Injury ends the jam like a call-off for the clocks: the period clock keeps running and no official timeout starts.
func TestInjuryEndsTheJamWithoutACalloff(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.SetInjury(18_000, jam, engine.Home, true))
	state := game.State()
	if state.Phase != engine.PhaseLineup || state.JamClock.Running || state.JamClock.BaseMs != 103_000 || !state.PeriodClock.Running || state.TimeoutClock.Running {
		t.Fatalf("injury should end the jam and leave the period clock running, got %+v", state)
	}
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if !home.Injury || home.Calloff || !away.Injury {
		t.Fatalf("injury is a jam-wide call with no call-off, got home %+v away %+v", home, away)
	}

	must(t, game.StartJam(48_000))
	next := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetLead(next, engine.Home, true))
	must(t, game.SetInjury(68_000, next, engine.Away, true))
	if home := scorecard(t, game, next, engine.Home); home.Calloff || !home.Injury {
		t.Fatalf("an injury on the other team should not record a call-off, got %+v", home)
	}
}

// Mirrors CRG ScoreBoard Team.restoreSnapshot: once undo restarts the jam, its jam-end flags are gone. JamLine delta: CRG also restores Lead and Lost from the snapshot.
func TestUndoingAnInjuryRestartsTheJamWithoutJamEndFlags(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.SetInjury(6_000, jam, engine.Home, true))
	if got := game.UndoableTransitions()[0]; got != engine.TransitionEndJam {
		t.Fatalf("an injury stop should be undoable as a jam end, got %v", got)
	}
	must(t, game.ClockUndo(7_000))
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if state := game.State(); state.Phase != engine.PhaseJam || home.Injury || away.Injury || home.Calloff || !home.DisplayLead() {
		t.Fatalf("undo should resume the jam without jam-end flags, got %+v home %+v away %+v", state, home, away)
	}
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff || home.Injury {
		t.Fatalf("a plain stop should then record the call-off, got %+v", home)
	}
}

// JamLine delta: CRG records a call-off for any team; WFTDA 2.2.2 lets only the Lead Jammer call off the jam, and a lost lead cannot call it off.
func TestOnlyTheLeadJammerCallsOffTheJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	if err := game.SetCalloff(5_000, jam, engine.Home, true); !errors.Is(err, engine.ErrNotLeadJammer) || game.State().Phase != engine.PhaseJam {
		t.Fatalf("a jammer without lead cannot call off, got %v", err)
	}
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.SetLost(jam, engine.Home, true))
	if err := game.SetCalloff(6_000, jam, engine.Home, true); !errors.Is(err, engine.ErrNotLeadJammer) {
		t.Fatalf("a jammer who lost lead cannot call off, got %v", err)
	}
	must(t, game.EndJam(7_000))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff {
		t.Fatalf("stopping the jam after lost lead is not a call-off, got %+v", home)
	}
	must(t, game.StartJam(37_000))
	next := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetLead(next, engine.Away, true))
	must(t, game.SetCalloff(40_000, next, engine.Away, true))
	if state, away := game.State(), scorecard(t, game, next, engine.Away); state.Phase != engine.PhaseLineup || state.JamClock.BaseMs != 117_000 || !away.Calloff {
		t.Fatalf("the lead jammer's call-off should end the jam, got %+v and %+v", state, away)
	}
	must(t, game.SetCalloff(41_000, next, engine.Away, false))
	if away := scorecard(t, game, next, engine.Away); away.Calloff {
		t.Fatalf("a mistaken call-off should be removable, got %+v", away)
	}
}

// Mirrors CRG ScoreBoard Team.stopJam checking isTimeAtEnd: a jam that runs its full time was not called off.
func TestAJamThatRunsOutIsNotACalloff(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.EndJam(125_000))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff {
		t.Fatalf("a full-length jam is not a call-off, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testUnStop without the fielding checks, which need skaters.
func TestUndoingACalloffRestartsTheJamWithLead(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff {
		t.Fatalf("a running jam has no call-off, got %+v", home)
	}
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff {
		t.Fatalf("stopping the jam while holding lead records the call-off, got %+v", home)
	}
	must(t, game.ClockUndo(17_000))
	if state, home := game.State(), scorecard(t, game, jam, engine.Home); state.Phase != engine.PhaseJam || home.Calloff || !home.DisplayLead() {
		t.Fatalf("undo should resume the jam with lead and no call-off, got %+v home %+v", state, home)
	}
}
