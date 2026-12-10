package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestAdvancingOvertimeTripDoesNotMarkLostLead(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	home := bout.StartOvertimeJam().Home()
	home.MarksLost(false)
	home.CompletesTrip(1)
	if card := home.Scorecard(); card.Lost {
		t.Fatalf("leaving the first overtime trip should not cost eligibility, got %+v", card)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testLostOnEligibleEndOfInitial. CRG sets Lost on Team ADD_TRIP; JamLine sets it on AdvanceTrip.
func TestJammerLosesEligibilityLeavingTheInitialTripWithoutLead(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().CompletesTrip(1)
	if home := jam.Home().Scorecard(); !home.Lost {
		t.Fatalf("the jammer should be ineligible for lead, got %+v", home)
	}
	jam.Away().EarnsLead()
	jam.Away().CompletesTrip(1)
	if away := jam.Away().Scorecard(); away.Lost || !away.DisplayLead() {
		t.Fatalf("the lead jammer keeps lead when leaving the initial trip, got %+v", away)
	}
}

// JamLine delta: CRG testNoLostOnIneligibleEndOfInitial keeps eligibility when the opponent already has Lead; WFTDA 2.2.2 marks any Jammer leaving the initial trip without Lead as ineligible to earn Lead.
func TestJammerLosesEligibilityLeavingInitialTripEvenWhenOtherTeamHasLead(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Away().EarnsLead()
	jam.Home().CompletesTrip(1)
	if home := jam.Home().Scorecard(); !home.Lost {
		t.Fatalf("leaving initial trip without lead should end eligibility even when away holds lead, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testDisplayLead.
func TestScoreboardShowsLeadUntilItIsLost(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	if card := home.Scorecard(); card.Lead || card.Lost || card.DisplayLead() {
		t.Fatalf("a new jam has no lead, got %+v", card)
	}
	for range 2 {
		home.EarnsLead()
		if card := home.Scorecard(); !card.DisplayLead() {
			t.Fatalf("lead should show, got %+v", card)
		}
	}
	home.MarksLost(true)
	if card := home.Scorecard(); !card.Lead || card.DisplayLead() {
		t.Fatalf("lost lead should keep Lead but hide it, got %+v", card)
	}
	home.MarksLost(false)
	if card := home.Scorecard(); !card.DisplayLead() {
		t.Fatalf("lead should show again, got %+v", card)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testCalloffAndInjuryUnsetEachOther. JamLine delta: EndJam does not auto-record Calloff; scorekeepers record Calloff and Injury independently of clock transitions.
func TestCalloffAndInjuryUnsetEachOther(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().EarnsLead()
	bout.EndJam(16_000)
	if home := jam.Home().Scorecard(); home.Calloff || home.Injury {
		t.Fatalf("stopping the jam should not auto-record call-off or injury, got %+v", home)
	}
	jam.Home().CallsOff(16_500)
	if home := jam.Home().Scorecard(); !home.Calloff || home.Injury {
		t.Fatalf("SetCalloff should record a call-off, got %+v", home)
	}
	jam.Home().CallsInjury(17_000)
	if home := jam.Home().Scorecard(); !home.Injury || home.Calloff {
		t.Fatalf("injury should replace the call-off, got %+v", home)
	}
	jam.Home().CallsOff(18_000)
	home, away := jam.Home().Scorecard(), jam.Away().Scorecard()
	if !home.Calloff || home.Injury || away.Injury {
		t.Fatalf("the call-off should replace the injury, got home %+v away %+v", home, away)
	}
	bout.Accepts(bout.game.SetScoresheetInjury(19_000, jam.jam, engine.Home, true))
	if home := jam.Home().Scorecard(); !home.Calloff || !home.Injury {
		t.Fatalf("the scoresheet can show both, got %+v", home)
	}
}

// JamLine delta from CRG ScoreBoard TeamImplTests.testNoCalloffOnInj: recording Injury marks both teams' scoresheets without stopping the jam clock; SBO/JT ends the jam separately.
func TestInjuryRecordsScoresheetWithoutEndingJam(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().EarnsLead()
	jam.Home().CallsInjury(18_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || !state.JamClock.Running || !state.PeriodClock.Running || state.TimeoutClock.Running {
		t.Fatalf("recording injury must not stop the running jam clock, got %+v", state)
	}
	home, away := jam.Home().Scorecard(), jam.Away().Scorecard()
	if !home.Injury || home.Calloff || !away.Injury {
		t.Fatalf("injury is a jam-wide call with no call-off, got home %+v away %+v", home, away)
	}
	bout.EndJam(19_000)
	state = bout.State()
	if state.Phase != engine.PhaseLineup || state.JamClock.Running || state.JamClock.BaseMs != 102_000 || !state.PeriodClock.Running {
		t.Fatalf("EndJam should stop the jam clock separately, got %+v", state)
	}

	bout.StartJam(48_000)
	next := bout.Jam(1, 2)
	next.Home().EarnsLead()
	next.Away().CallsInjury(68_000)
	if home := next.Home().Scorecard(); home.Calloff || !home.Injury {
		t.Fatalf("an injury on the other team should not record a call-off, got %+v", home)
	}
}

// JamLine delta from CRG ScoreBoard Team.restoreSnapshot: clock undo of EndJam restarts the jam without rewinding any scorekeeper entries (Lead, Lost, Calloff, Injury).
func TestUndoingEndJamPreservesScorekeeperFlags(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().EarnsLead()
	jam.Home().CallsInjury(6_000)
	bout.EndJam(7_000)
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionEndJam {
		t.Fatalf("EndJam should be undoable, got %v", got)
	}
	bout.UndoesClock(8_000)
	home, away := jam.Home().Scorecard(), jam.Away().Scorecard()
	if state := bout.State(); state.Phase != engine.PhaseJam || !home.Injury || !away.Injury || home.Calloff || !home.DisplayLead() {
		t.Fatalf("clock undo should resume the jam while preserving scorekeeper flags, got %+v home %+v away %+v", state, home, away)
	}
	bout.EndJam(16_000)
	if home := jam.Home().Scorecard(); home.Calloff || !home.Injury {
		t.Fatalf("a plain stop should leave scorekeeper flags untouched, got %+v", home)
	}
}

// Match CRG ScoreBoard: allow recording Calloff even if Lead was not tapped first so NSOs are never blocked mid-jam. JamLine delta: SetCalloff only records the scoresheet flag and does not end the jam.
func TestScorekeeperCanRecordCalloffEvenWithoutLeadTappedFirst(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().CallsOff(5_000)
	if bout.State().Phase != engine.PhaseJam {
		t.Fatalf("calloff must not end the running jam, got %v", bout.State().Phase)
	}
	if home := jam.Home().Scorecard(); !home.Calloff {
		t.Fatalf("expected call-off to be recorded, got %+v", home)
	}
	bout.EndJam(6_000)
	bout.StartJam(37_000)
	next := bout.Jam(1, 2).Away()
	next.EarnsLead()
	next.CallsOff(40_000)
	if state, away := bout.State(), next.Scorecard(); state.Phase != engine.PhaseJam || !away.Calloff {
		t.Fatalf("recording call-off should keep the jam running until SBO ends it, got %+v and %+v", state, away)
	}
	bout.EndJam(40_500)
	if state := bout.State(); state.Phase != engine.PhaseLineup || state.JamClock.BaseMs != 116_500 {
		t.Fatalf("EndJam should stop the jam clock cleanly, got %+v", state)
	}
	next.ClearsCalloff(41_000)
	if away := next.Scorecard(); away.Calloff {
		t.Fatalf("a mistaken call-off should be removable, got %+v", away)
	}
}

// Mirrors CRG ScoreBoard Team.stopJam checking isTimeAtEnd: a jam that runs its full time was not called off.
func TestAJamThatRunsOutIsNotACalloff(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.EarnsLead()
	bout.EndJam(125_000)
	if card := home.Scorecard(); card.Calloff {
		t.Fatalf("a full-length jam is not a call-off, got %+v", card)
	}
}

// Ported from CRG ScoreBoard TeamImplTests.testUnStop without the fielding checks, which need skaters. JamLine delta: EndJam does not auto-set Calloff and ClockUndo preserves scorekeeper flags.
func TestUndoingEndJamRestartsTheJamWithLead(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.EarnsLead()
	if card := home.Scorecard(); card.Calloff {
		t.Fatalf("a running jam has no call-off, got %+v", card)
	}
	bout.EndJam(16_000)
	if card := home.Scorecard(); card.Calloff {
		t.Fatalf("stopping the jam must not auto-record call-off, got %+v", card)
	}
	bout.UndoesClock(17_000)
	if state, card := bout.State(), home.Scorecard(); state.Phase != engine.PhaseJam || card.Calloff || !card.DisplayLead() {
		t.Fatalf("undo should resume the jam with lead and no call-off, got %+v home %+v", state, card)
	}
}

func TestSetCalloffAllowsExpiredJamAndReconciliationAndGuardsStaleTime(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	jam1 := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam1.Home().EarnsLead()
	jam1.Home().CallsOff(121_000)
	if home := jam1.Home().Scorecard(); !home.Calloff {
		t.Fatalf("expected calloff to be recorded even at clock expiry, got %+v", home)
	}
	bout.EndJam(121_500)
	// Stale timestamp rejection on SetInjury after SetCalloff (ENG-E01).
	jam1.Home().ClearsCalloff(123_000)
	bout.Refuses(engine.ErrStaleTransition, "stale SetInjury after SetCalloff should fail", func() {
		bout.Accepts(bout.game.SetInjury(122_500, jam1.jam, engine.Home, false))
	})
	bout.StartJam(155_000)
	jam2 := bout.Jam(2, 1)
	jam2.Home().EarnsLead()
	bout.EndJam(220_000)
	// Final-jam reconciliation stays open in PhaseRegulationEnded until the HNSO finalizes the bout.
	jam2.Home().CallsOff(221_000)
}
