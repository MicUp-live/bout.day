package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestAdvancingOvertimeTripDoesNotMarkLostLead(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	jam := startOvertimeJam(t, game)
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

// JamLine delta: CRG testNoLostOnIneligibleEndOfInitial keeps eligibility when the opponent already has Lead; WFTDA 2.2.2 marks any Jammer leaving the initial trip without Lead as ineligible to earn Lead.
func TestJammerLosesEligibilityLeavingInitialTripEvenWhenOtherTeamHasLead(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Away, true))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	if home := scorecard(t, game, jam, engine.Home); !home.Lost {
		t.Fatalf("leaving initial trip without lead should end eligibility even when away holds lead, got %+v", home)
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

// Ported from CRG ScoreBoard TeamImplTests.testCalloffAndInjuryUnsetEachOther. JamLine delta: EndJam does not auto-record Calloff; scorekeepers record Calloff and Injury independently of clock transitions.
func TestCalloffAndInjuryUnsetEachOther(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff || home.Injury {
		t.Fatalf("stopping the jam should not auto-record call-off or injury, got %+v", home)
	}
	must(t, game.SetCalloff(16_500, jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff || home.Injury {
		t.Fatalf("SetCalloff should record a call-off, got %+v", home)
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

// JamLine delta from CRG ScoreBoard TeamImplTests.testNoCalloffOnInj: recording Injury marks both teams' scoresheets without stopping the jam clock; SBO/JT ends the jam separately.
func TestInjuryRecordsScoresheetWithoutEndingJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.SetInjury(18_000, jam, engine.Home, true))
	state := game.State()
	if state.Phase != engine.PhaseJam || !state.JamClock.Running || !state.PeriodClock.Running || state.TimeoutClock.Running {
		t.Fatalf("recording injury must not stop the running jam clock, got %+v", state)
	}
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if !home.Injury || home.Calloff || !away.Injury {
		t.Fatalf("injury is a jam-wide call with no call-off, got home %+v away %+v", home, away)
	}
	must(t, game.EndJam(19_000))
	state = game.State()
	if state.Phase != engine.PhaseLineup || state.JamClock.Running || state.JamClock.BaseMs != 102_000 || !state.PeriodClock.Running {
		t.Fatalf("EndJam should stop the jam clock separately, got %+v", state)
	}

	must(t, game.StartJam(48_000))
	next := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetLead(next, engine.Home, true))
	must(t, game.SetInjury(68_000, next, engine.Away, true))
	if home := scorecard(t, game, next, engine.Home); home.Calloff || !home.Injury {
		t.Fatalf("an injury on the other team should not record a call-off, got %+v", home)
	}
}

// JamLine delta from CRG ScoreBoard Team.restoreSnapshot: clock undo of EndJam restarts the jam without rewinding any scorekeeper entries (Lead, Lost, Calloff, Injury).
func TestUndoingEndJamPreservesScorekeeperFlags(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.SetInjury(6_000, jam, engine.Home, true))
	must(t, game.EndJam(7_000))
	if got := game.UndoableTransitions()[0]; got != engine.TransitionEndJam {
		t.Fatalf("EndJam should be undoable, got %v", got)
	}
	must(t, game.ClockUndo(8_000))
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if state := game.State(); state.Phase != engine.PhaseJam || !home.Injury || !away.Injury || home.Calloff || !home.DisplayLead() {
		t.Fatalf("clock undo should resume the jam while preserving scorekeeper flags, got %+v home %+v away %+v", state, home, away)
	}
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff || !home.Injury {
		t.Fatalf("a plain stop should leave scorekeeper flags untouched, got %+v", home)
	}
}

// Match CRG ScoreBoard: allow recording Calloff even if Lead was not tapped first so NSOs are never blocked mid-jam. JamLine delta: SetCalloff only records the scoresheet flag and does not end the jam.
func TestScorekeeperCanRecordCalloffEvenWithoutLeadTappedFirst(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetCalloff(5_000, jam, engine.Home, true))
	if game.State().Phase != engine.PhaseJam {
		t.Fatalf("calloff must not end the running jam, got %v", game.State().Phase)
	}
	if home := scorecard(t, game, jam, engine.Home); !home.Calloff {
		t.Fatalf("expected call-off to be recorded, got %+v", home)
	}
	must(t, game.EndJam(6_000))
	must(t, game.StartJam(37_000))
	next := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetLead(next, engine.Away, true))
	must(t, game.SetCalloff(40_000, next, engine.Away, true))
	if state, away := game.State(), scorecard(t, game, next, engine.Away); state.Phase != engine.PhaseJam || !away.Calloff {
		t.Fatalf("recording call-off should keep the jam running until SBO ends it, got %+v and %+v", state, away)
	}
	must(t, game.EndJam(40_500))
	if state := game.State(); state.Phase != engine.PhaseLineup || state.JamClock.BaseMs != 116_500 {
		t.Fatalf("EndJam should stop the jam clock cleanly, got %+v", state)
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

// Ported from CRG ScoreBoard TeamImplTests.testUnStop without the fielding checks, which need skaters. JamLine delta: EndJam does not auto-set Calloff and ClockUndo preserves scorekeeper flags.
func TestUndoingEndJamRestartsTheJamWithLead(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff {
		t.Fatalf("a running jam has no call-off, got %+v", home)
	}
	must(t, game.EndJam(16_000))
	if home := scorecard(t, game, jam, engine.Home); home.Calloff {
		t.Fatalf("stopping the jam must not auto-record call-off, got %+v", home)
	}
	must(t, game.ClockUndo(17_000))
	if state, home := game.State(), scorecard(t, game, jam, engine.Home); state.Phase != engine.PhaseJam || home.Calloff || !home.DisplayLead() {
		t.Fatalf("undo should resume the jam with lead and no call-off, got %+v home %+v", state, home)
	}
}

func TestSetCalloffAllowsExpiredJamAndReconciliationAndGuardsStaleTime(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam1, engine.Home, true))
	must(t, game.SetCalloff(121_000, jam1, engine.Home, true))
	if home := scorecard(t, game, jam1, engine.Home); !home.Calloff {
		t.Fatalf("expected calloff to be recorded even at clock expiry, got %+v", home)
	}
	must(t, game.EndJam(121_500))
	// Stale timestamp rejection on SetInjury after SetCalloff (ENG-E01).
	must(t, game.SetCalloff(123_000, jam1, engine.Home, false))
	if err := game.SetInjury(122_500, jam1, engine.Home, false); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale SetInjury after SetCalloff should fail, got %v", err)
	}
	must(t, game.StartJam(155_000))
	jam2 := engine.JamID{Period: 2, Number: 1}
	must(t, game.SetLead(jam2, engine.Home, true))
	must(t, game.EndJam(220_000))
	// Final-jam reconciliation stays open in PhaseRegulationEnded until the HNSO finalizes the bout.
	must(t, game.SetCalloff(221_000, jam2, engine.Home, true))
}
