package contracts

import (
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testStartJam_suddenScoring. That test sets IN_SUDDEN_SCORING directly; CRG GameImpl._preparePeriod derives it from the same thresholds at period start, so a zero point difference enters sudden scoring at 0-0 there too.
func TestScoreboardOperatorStartsAShortenedSuddenScoringJam(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.SuddenScoring = true
	rules.SuddenScoringMinPointsDifference = 0
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	state := bout.State()
	if !state.InSuddenScoring || !state.JamClock.Running || state.JamClock.MaxMs != 60_000 {
		t.Fatalf("unexpected sudden scoring jam: %+v", state)
	}
	bout.Jam(1, 1).Away().Trip(1).Scores(2)
	if bout.Score().Away != 2 {
		t.Fatalf("the initial trip should score under sudden scoring, got %+v", bout.Score())
	}
}

func TestManualSuddenScoringOverridesPeriodPreparation(t *testing.T) {
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetSuddenScoring(1, true))
	must(t, g.StartJam(1000))
	if g.State().JamClock.MaxMs != 60000 {
		t.Fatal("expected shortened jam")
	}
	must(t, g.EndJam(2000))
	must(t, g.SetSuddenScoring(3000, false))
	must(t, g.StartJam(32000))
	if g.State().InSuddenScoring || g.State().JamClock.MaxMs != 120000 {
		t.Fatal("expected normal jam")
	}
}

func suddenScoringHalftime(t *testing.T, homePoints, awayPoints int) *bout {
	t.Helper()
	rules := shortPeriodRules()
	rules.SuddenScoring = true
	rules.MaxPointsPerTrip = 0
	bout := newBout(t, rules)
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().CompletesInitialTripThenScores(homePoints)
	jam.Away().CompletesInitialTripThenScores(awayPoints)
	bout.EndJam(70_000)
	bout.StartJam(100_000)
	return bout
}

func TestScoreboardOperatorEntersSuddenScoringFromTheHalftimeScore(t *testing.T) {
	bout := suddenScoringHalftime(t, 160, 10)
	state := bout.State()
	if state.Period != 2 || !state.InSuddenScoring || state.JamClock.MaxMs != 60_000 {
		t.Fatalf("a 150-point gap with the trailing team at 25 or fewer should trigger sudden scoring, got %+v", state)
	}
	scorecard, _ := bout.Jam(2, 1).Away().LookupScorecard()
	if !scorecard.ImmediateScoring {
		t.Fatalf("sudden scoring jams have no initial trip, got %+v", scorecard)
	}
}

func TestScoreboardOperatorStaysInRegularPlayWhenTheTrailingTeamHasScored(t *testing.T) {
	bout := suddenScoringHalftime(t, 200, 30)
	if state := bout.State(); state.InSuddenScoring || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("a trailing team above 25 points should keep regular jams, got %+v", state)
	}
}

// Mirrors CRG ScoreBoard ClockImpl: overtime jams use the regular jam duration even under sudden scoring.
func TestScoreboardOperatorRunsAFullOvertimeJamDuringSuddenScoring(t *testing.T) {
	rules := shortPeriodRules()
	rules.SuddenScoring = true
	rules.SuddenScoringMinPointsDifference = 0
	bout := newBout(t, rules)
	bout.StartOvertimeJam()
	if state := bout.State(); !state.InSuddenScoring || !state.InOvertime || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("unexpected overtime jam under sudden scoring: %+v", state)
	}
}
