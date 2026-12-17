package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestPLTReportsInjuryWithoutStoppingClock(t *testing.T) {
	g := newGame(t, injuryRules())
	j := g.NextJamID()
	must(t, g.StartJam(1000))
	must(t, g.RecordSkaterInjury(2000, j, engine.Home, "h", true))
	if s := g.State(); !s.InjuryReported || !s.JamClock.Running || s.Phase != engine.PhaseJam {
		t.Fatalf("PLT must only cue SBO: %+v", s)
	}
	must(t, g.EndJam(3000))
	must(t, g.ClockUndo(4000))
	if !g.State().InjuryReported {
		t.Fatal("undoing whistle lost injury")
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartJam_injuryContiunuation. CRG calls the timeout during the jam; WFTDA 1.3 allows timeouts only between jams, so officials end the jam first. CRG advances the trip when lead is set; JamLine scorekeepers advance trips explicitly.
func TestScoreboardOperatorStartsAnInjuryContinuationJam(t *testing.T) {
	bout := newBout(t, injuryRules())
	next := bout.PlayJams(6, 1_000)
	injured := bout.Jam(1, 7).Home()
	bout.StartJam(next)
	injured.EarnsLead()
	injured.CompletesTrip(1)
	injured.CompletesTrip(2)
	bout.EndJam(next + 35_000)
	bout.StartOfficialTimeout(next + 36_000)
	bout.MarksInjuryContinuation(next+37_000, true)
	bout.EndOfficialTimeout(next + 60_000)
	bout.StartJam(next + 70_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 8 || !state.PeriodClock.Running || state.InjuryContinuationUpcoming ||
		!state.JamClock.Running || state.JamClock.MaxMs != 85_000 || state.JamClock.ComputeDisplayMs(next+70_000) != 85_000 {
		t.Fatalf("unexpected continuation jam: %+v", state)
	}
	continued := bout.Jam(1, 8)
	home, _ := continued.Home().LookupScorecard()
	away, _ := continued.Away().LookupScorecard()
	if !home.Lead || home.FirstTrip != 4 || len(home.Trips) != 4 || away.Lead || away.FirstTrip != 1 || len(away.Trips) != 1 {
		t.Fatalf("lead and trip numbers should carry into the continuation, got home %+v away %+v", home, away)
	}
	bout.Refuses(engine.ErrInvalidTrip, "trips from the injured jam belong to its own scorecard", func() { continued.Home().Trip(3).Scores(4) })
	continued.Home().Trip(4).Scores(4)
	bout.EndJam(next + 80_000)
	bout.StartJam(next + 110_000)
	if state := bout.State(); state.JamClock.MaxMs != 120_000 {
		t.Fatalf("the jam after the continuation should get full time, got %+v", state)
	}
}

func TestScoreboardOperatorRequiresEndedJamBeforeFlaggingContinuation(t *testing.T) {
	enabled := newBout(t, injuryRules())
	enabled.Refuses(engine.ErrInvalidTransition, "continuation needs an injured jam to continue", func() { enabled.MarksInjuryContinuation(1_000, true) })
	enabled.StartJam(1_000)
	enabled.Refuses(engine.ErrInvalidTransition, "continuation is flagged after the injured jam ends", func() { enabled.MarksInjuryContinuation(2_000, true) })
}

// Mirrors CRG ScoreBoard's extend-the-period path: a continuation after the period clock expired stays in that period.
func TestScoreboardOperatorContinuesAnInjuryJamAfterThePeriodClockExpires(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(65_000)
	bout.MarksInjuryContinuation(66_000, true)
	bout.StartJam(95_000)
	state := bout.State()
	if state.Period != 1 || state.Jam != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || state.JamClock.MaxMs != 56_000 {
		t.Fatalf("unexpected continuation after period expiry: %+v", state)
	}
	bout.EndJam(100_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("the period should close again after the continuation, got %+v", state)
	}
	bout.StartJam(130_000)
	if state := bout.State(); state.Period != 2 || state.Jam != 1 {
		t.Fatalf("the next jam should open the second period, got %+v", state)
	}
}

// Mirrors CRG ScoreBoard JamImpl.start: continuing an overtime jam keeps overtime scoring.
func TestScoreboardOperatorContinuesAnInjuredOvertimeJam(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	ended := bout.EndRegulation()
	bout.StartOvertime(ended)
	bout.StartJam(ended + 60_000)
	bout.Jam(2, 2).Home().Trip(1).Scores(2)
	bout.EndJam(ended + 80_000)
	bout.MarksInjuryContinuation(ended+81_000, true)
	bout.StartJam(ended + 110_000)
	state := bout.State()
	home, _ := bout.Jam(2, 3).Home().LookupScorecard()
	if !state.InOvertime || state.Period != 2 || state.JamClock.MaxMs != 100_000 || !home.ImmediateScoring || home.FirstTrip != 2 {
		t.Fatalf("unexpected overtime continuation: %+v %+v", state, home)
	}
}

func TestScoreboardOperatorWaitsOutTheGapBeforeAContinuationAfterThePeriodExpires(t *testing.T) {
	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(55_000)
	bout.MarksInjuryContinuation(56_000, true)
	bout.StartJam(85_000)
	if state := bout.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.PeriodClock.BaseMs != 0 || state.JamClock.MaxMs != 66_000 {
		t.Fatalf("the continuation should still start in the expired period, got %+v", state)
	}
}

func TestInjuryContinuationPreservesLostAndStarPassAndGuardsEmptyClock(t *testing.T) {
	bout := newBout(t, injuryRules())
	jam1 := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam1.Home().EarnsLead()
	jam1.Home().CompletesTrip(1)
	jam1.Home().Trip(2).PassesStar()
	jam1.Away().CompletesTrip(1) // Away leaves initial trip without lead -> Lost=true
	bout.EndJam(31_000)
	bout.MarksInjuryContinuation(32_000, true)
	// Stale timestamp rejection (ENG-E01).
	bout.Refuses(engine.ErrStaleTransition, "stale SetInjuryContinuationUpcoming should fail", func() { bout.MarksInjuryContinuation(31_500, false) })
	bout.StartJam(65_000)
	jam2 := bout.Jam(1, 2)
	home, away := jam2.Home().Scorecard(), jam2.Away().Scorecard()
	if !home.Lead || !home.Lost || home.DisplayLead() || home.StarPassTrip != 2 {
		t.Fatalf("continuation must preserve Lead, Lost, and StarPassTrip, got %+v", home)
	}
	if !away.Lost {
		t.Fatalf("continuation must preserve Away Lost eligibility, got %+v", away)
	}
	jam2.Home().ClearsStarPass()
	jam2.Home().Trip(3).PassesStar()
}
