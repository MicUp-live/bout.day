package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestScoreboardOperatorStartsNextJamAfterConfiguredLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.LineupDurationMs = 20_000
	game := newGame(t, rules)
	if state := game.State(); state.Phase != engine.PhaseScheduled || state.Period != 0 || state.Jam != 0 || state.PeriodClock.Running {
		t.Fatalf("unexpected scheduled state: %+v", state)
	}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	firstJam := game.State()
	if firstJam.Phase != engine.PhaseJam || firstJam.Period != 1 || firstJam.Jam != 1 ||
		!firstJam.PeriodClock.Running || !firstJam.JamClock.Running ||
		firstJam.PeriodClock.ComputeDisplayMs(1_000) != 1_800_000 || firstJam.JamClock.ComputeDisplayMs(1_000) != 120_000 {
		t.Fatalf("unexpected first jam state: %+v", firstJam)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	lineup := game.State()
	if lineup.Phase != engine.PhaseLineup || lineup.JamClock.Running || lineup.JamClock.BaseMs != 70_000 ||
		lineup.PeriodClock != firstJam.PeriodClock || !lineup.LineupClock.Running || lineup.LineupClock.ComputeDisplayMs(71_000) != 20_000 {
		t.Fatalf("unexpected lineup state: %+v", lineup)
	}
	if err := game.StartJam(70_999); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != lineup {
		t.Fatalf("normal start should wait for the configured lineup, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(71_000); err != nil {
		t.Fatal(err)
	}
	secondJam := game.State()
	if secondJam.Phase != engine.PhaseJam || secondJam.Jam != 2 || secondJam.Period != 1 || secondJam.JamStartLate ||
		secondJam.PeriodClock != firstJam.PeriodClock || !secondJam.JamClock.Running || secondJam.JamClock.BaseMs != 120_000 || secondJam.LineupClock.Running {
		t.Fatalf("unexpected second jam state: %+v", secondJam)
	}
}

func TestScoreboardOperatorCanRecordALateJamStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(85_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || !state.JamStartLate || state.JamClock.StartedAtServerMs != 85_000 {
		t.Fatalf("the late jam should start with a warning, got %+v", state)
	}
	if err := game.EndJam(90_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(120_000); err != nil {
		t.Fatal(err)
	}
	if game.State().JamStartLate {
		t.Fatal("an on-time jam should clear the previous late-start warning")
	}
}

func TestScoreboardOperatorFinishesJamAfterPeriodClockExpires(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	before := game.State()
	if err := game.EndPeriod(61_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != before {
		t.Fatalf("a period cannot end during an active jam, got %v and %+v", err, game.State())
	}
	if before.PeriodClock.ComputeDisplayMs(81_000) != 0 || before.JamClock.ComputeDisplayMs(81_000) != 40_000 {
		t.Fatalf("jam should retain time after the period clock reaches zero, got %+v", before)
	}
	if err := game.EndJam(81_000); err != nil {
		t.Fatal(err)
	}
	betweenPeriods := game.State()
	if betweenPeriods.Phase != engine.PhaseBetweenPeriods || betweenPeriods.PeriodClock.Running || betweenPeriods.LineupClock.Running {
		t.Fatalf("unexpected end-of-period state: %+v", betweenPeriods)
	}
	if err := game.StartJam(110_999); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != betweenPeriods {
		t.Fatalf("a new period must still wait for the minimum jam gap, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(111_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 2 || state.Jam != 1 ||
		state.PeriodClock.ComputeDisplayMs(111_000) != 60_000 || state.JamStartLate {
		t.Fatalf("unexpected first jam of the second period: %+v", state)
	}
}

func TestScoreboardOperatorClosesSinglePeriodWhenTimeExpiresDuringLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	before := game.State()
	if before.Phase != engine.PhaseLineup || before.LineupClock.ComputeDisplayMs(76_000) != 10_000 {
		t.Fatalf("the published lineup clock should cap at period expiry before any close command, got %+v", before)
	}
	if err := game.StartJam(50_000); !errors.Is(err, engine.ErrStaleTransition) || game.State() != before {
		t.Fatalf("a stale command must leave the state unchanged, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(56_000); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != before {
		t.Fatalf("normal start cannot bypass the lineup when remaining period time is short, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(61_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != before {
		t.Fatalf("a jam cannot start once the period expires, got %v and %+v", err, game.State())
	}
	if err := game.EndPeriod(76_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.PeriodClock.Running ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 10_000 {
		t.Fatalf("lineup should stop at the period boundary, got %+v", state)
	}
	ended := game.State()
	if err := game.StartJam(180_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != ended {
		t.Fatalf("a normal start must leave regulation closed, got %v and %+v", err, game.State())
	}
}

func TestScoreboardOperatorStartsNextJamAfterReportingPreviousEndLate(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(126_000); err != nil {
		t.Fatal(err)
	}
	lineup := game.State()
	if lineup.Phase != engine.PhaseLineup || lineup.LineupClock.ComputeDisplayMs(126_000) != 5_000 {
		t.Fatalf("lineup should already have five seconds elapsed, got %+v", lineup)
	}
	if err := game.StartJam(150_999); !errors.Is(err, engine.ErrLineupInProgress) {
		t.Fatalf("lineup should still have one millisecond remaining, got %v", err)
	}
	if err := game.StartJam(151_000); err != nil {
		t.Fatal(err)
	}
}

func TestScoreboardOperatorReportsJamEndAfterPeriodExpiredDuringLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 123_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(126_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock.Running ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 3_000 {
		t.Fatalf("lineup should stop three seconds after the jam expired, got %+v", state)
	}
}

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
