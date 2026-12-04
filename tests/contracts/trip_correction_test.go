package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard TeamImplTests.testSetStarPass, which only shows setting and clearing the pass is idempotent. The point hand-back mirrors CRG TeamJamImpl STAR_PASS_TRIP and ScoringTripImpl AFTER_S_P: clearing the pass trip unsets AFTER_S_P on the last trip, which cascades back to every earlier trip.
func TestScorekeeperClearsAMistakenStarPass(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	must(t, game.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}))
	must(t, game.AdvanceTrip(jam, engine.Home, 2))
	must(t, game.SetTripScore(jam, engine.Home, 3, engine.TripScore{BeforeStarPass: 1}))
	must(t, game.RecordStarPass(jam, engine.Home, 3))
	must(t, game.RecordStarPass(jam, engine.Home, 3))
	must(t, game.SetTripScore(jam, engine.Home, 3, engine.TripScore{BeforeStarPass: 1, AfterStarPass: 1}))
	must(t, game.AdvanceTrip(jam, engine.Home, 3))
	must(t, game.SetTripScore(jam, engine.Home, 4, engine.TripScore{AfterStarPass: 3}))
	if home := scorecard(t, game, jam, engine.Home); home.StarPassTrip != 3 {
		t.Fatalf("the star pass should be recorded once, got %+v", home)
	}
	must(t, game.ClearStarPass(jam, engine.Home))
	must(t, game.ClearStarPass(jam, engine.Home))
	home := scorecard(t, game, jam, engine.Home)
	want := []engine.TripScore{{}, {BeforeStarPass: 4}, {BeforeStarPass: 2}, {BeforeStarPass: 3}}
	if home.StarPassTrip != 0 || len(home.Trips) != len(want) {
		t.Fatalf("the star pass should be gone, got %+v", home)
	}
	for i := range want {
		if home.Trips[i] != want[i] {
			t.Fatalf("trip %d should credit the original jammer, got %+v", i+1, home.Trips)
		}
	}
	if score := game.Score(); score.Home != 9 {
		t.Fatalf("clearing the pass should not change the total, got %+v", score)
	}
	if err := game.SetTripScore(jam, engine.Home, 4, engine.TripScore{AfterStarPass: 3}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("no trip should credit a new jammer after the clear, got %v", err)
	}
	must(t, game.RecordStarPass(jam, engine.Home, 3))
	if home := scorecard(t, game, jam, engine.Home); home.StarPassTrip != 3 || home.Trips[3] != (engine.TripScore{AfterStarPass: 3}) {
		t.Fatalf("the real pass should be recordable after the clear, got %+v", home)
	}
}

// JamLine delta: CRG STAR_PASS leaves Lost=false when the opponent already holds Lead; WFTDA 2.2.2/2.2.4 renders any Jammer passing the Star ineligible to earn or hold Lead. Clearing the pass leaves Lost set, as in CRG.
func TestJammerLosesLeadByPassingTheStar(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(jam, engine.Home, true))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	must(t, game.RecordStarPass(jam, engine.Home, 2))
	must(t, game.RecordStarPass(jam, engine.Away, 1))
	home, away := scorecard(t, game, jam, engine.Home), scorecard(t, game, jam, engine.Away)
	if !home.Lead || !home.Lost || home.DisplayLead() || !away.Lost {
		t.Fatalf("passing the star ends lead eligibility for both teams, got home %+v away %+v", home, away)
	}
	if err := game.SetLead(jam, engine.Away, true); !errors.Is(err, engine.ErrStarAlreadyPassed) {
		t.Fatalf("a team that passed the star cannot earn lead, got %v", err)
	}
	must(t, game.ClearStarPass(jam, engine.Home))
	if home := scorecard(t, game, jam, engine.Home); !home.Lost {
		t.Fatalf("clearing the pass should not restore lead by itself, got %+v", home)
	}
	must(t, game.SetLost(jam, engine.Home, false))
	if err := game.SetLead(jam, engine.Home, true); err != nil {
		t.Fatalf("restoring eligibility after clearing the pass should allow lead, got %v", err)
	}

	open := newGame(t, engine.StandardFlatTrackRules())
	must(t, open.StartJam(1_000))
	must(t, open.RecordStarPass(jam, engine.Home, 1))
	if home := scorecard(t, open, jam, engine.Home); !home.Lost {
		t.Fatalf("passing on the initial trip while lead is open should end eligibility, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamJamImplTests.testRemoveInitialPassAfterStarPass. CRG scores the initial trip through a test-only shortcut; JamLine only scores initial trips in immediate scoring, so this runs in overtime.
func TestScorekeeperRemovesTheInitialTripAfterAStarPass(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	jam := startOvertimeJam(t, game)
	must(t, game.RecordStarPass(jam, engine.Home, 1))
	must(t, game.SetTripScore(jam, engine.Home, 1, engine.TripScore{AfterStarPass: 2}))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	must(t, game.SetTripScore(jam, engine.Home, 2, engine.TripScore{AfterStarPass: 3}))
	if score := game.Score(); score.Home != 5 {
		t.Fatalf("both trips should score, got %+v", score)
	}
	must(t, game.RemoveScoringTrip(jam, engine.Home, 1))
	home := scorecard(t, game, jam, engine.Home)
	if len(home.Trips) != 1 || home.Trips[0] != (engine.TripScore{AfterStarPass: 3}) || home.StarPassTrip != 1 || game.Score().Home != 3 {
		t.Fatalf("the remaining trip should renumber and stay after the pass, got %+v and %+v", home, game.Score())
	}
}

// Ported from CRG ScoreBoard TeamJamImplTests.testRemoveInitialWhenItIsTheOnlyTrip, in overtime for the same reason as the star pass port above.
func TestScorekeeperRemovesTheOnlyTrip(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	jam := startOvertimeJam(t, game)
	for range 2 {
		must(t, game.SetTripScore(jam, engine.Home, 1, engine.TripScore{BeforeStarPass: 2}))
		must(t, game.RemoveScoringTrip(jam, engine.Home, 1))
		home := scorecard(t, game, jam, engine.Home)
		if len(home.Trips) != 1 || home.Trips[0] != (engine.TripScore{}) || game.Score().Home != 0 {
			t.Fatalf("the only trip should stay with no points, got %+v and %+v", home, game.Score())
		}
	}
}

// Mirrors CRG ScoreBoard ScoringTripImpl REMOVE and TeamJamImpl.itemRemoved. CRG's loop there has no break, so removing the star pass trip moves the pass to trip 2; JamLine hands it to the following trip as the loop intends, or clears it when none follows.
func TestScorekeeperRemovesAMistakenTrip(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	for trip, points := range []int{1, 2, 3, 4} {
		must(t, game.AdvanceTrip(jam, engine.Home, trip+1))
		must(t, game.SetTripScore(jam, engine.Home, trip+2, engine.TripScore{BeforeStarPass: points}))
	}
	must(t, game.RecordStarPass(jam, engine.Home, 4))
	must(t, game.RemoveScoringTrip(jam, engine.Home, 4))
	home := scorecard(t, game, jam, engine.Home)
	if len(home.Trips) != 4 || home.StarPassTrip != 4 || home.Trips[3] != (engine.TripScore{AfterStarPass: 4}) || game.Score().Home != 7 {
		t.Fatalf("the following trip should take over the pass, got %+v and %+v", home, game.Score())
	}
	must(t, game.RemoveScoringTrip(jam, engine.Home, 2))
	home = scorecard(t, game, jam, engine.Home)
	if len(home.Trips) != 3 || home.StarPassTrip != 3 || home.Trips[1] != (engine.TripScore{BeforeStarPass: 2}) || game.Score().Home != 6 {
		t.Fatalf("later trips should renumber with the pass, got %+v and %+v", home, game.Score())
	}
	must(t, game.RemoveScoringTrip(jam, engine.Home, 3))
	home = scorecard(t, game, jam, engine.Home)
	if len(home.Trips) != 2 || home.StarPassTrip != 0 || game.Score().Home != 2 {
		t.Fatalf("removing the last trip should take its pass with it, got %+v and %+v", home, game.Score())
	}
	if err := game.RemoveScoringTrip(jam, engine.Home, 1); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("points cannot move onto the scoreless initial trip, got %v", err)
	}
	if err := game.RemoveScoringTrip(jam, engine.Home, 3); !errors.Is(err, engine.ErrInvalidTrip) {
		t.Fatalf("only recorded trips can be removed, got %v", err)
	}
	must(t, game.SetTripScore(jam, engine.Home, 2, engine.TripScore{}))
	must(t, game.RemoveScoringTrip(jam, engine.Home, 1))
	if home := scorecard(t, game, jam, engine.Home); len(home.Trips) != 1 {
		t.Fatalf("a mistaken advance off the initial trip should be removable, got %+v", home)
	}
}

// Mirrors CRG ScoreBoard TeamJam.setupInjuryContinuation: trips before a continuation's first trip belong to the injured jam.
func TestScorekeeperRemovesTheOnlyTripOfAContinuation(t *testing.T) {
	game := newGame(t, injuryRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	must(t, game.EndJam(20_000))
	must(t, game.SetInjuryContinuationUpcoming(21_000, true))
	must(t, game.StartJam(50_000))
	continued := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetTripScore(continued, engine.Home, 3, engine.TripScore{BeforeStarPass: 2}))
	if err := game.RemoveScoringTrip(continued, engine.Home, 2); !errors.Is(err, engine.ErrInvalidTrip) {
		t.Fatalf("the injured jam's trips are not on this scorecard, got %v", err)
	}
	must(t, game.RemoveScoringTrip(continued, engine.Home, 3))
	if home := scorecard(t, game, continued, engine.Home); len(home.Trips) != 3 || home.Trips[2] != (engine.TripScore{}) || game.Score().Home != 0 {
		t.Fatalf("the continuation's only trip should stay with no points, got %+v", home)
	}
}
