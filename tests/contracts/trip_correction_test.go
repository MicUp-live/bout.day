package contracts

import (
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard TeamImplTests.testSetStarPass, which only shows setting and clearing the pass is idempotent. The point hand-back mirrors CRG TeamJamImpl STAR_PASS_TRIP and ScoringTripImpl AFTER_S_P: clearing the pass trip unsets AFTER_S_P on the last trip, which cascades back to every earlier trip.
func TestScorekeeperClearsAMistakenStarPass(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.CompletesTrip(1)
	home.Trip(2).Scores(4)
	home.CompletesTrip(2)
	home.Trip(3).Scores(1)
	home.Trip(3).PassesStar()
	bout.Again("recording the same star pass twice is harmless", func() { home.Trip(3).PassesStar() })
	home.Trip(3).SplitsScore(1, 1)
	home.CompletesTrip(3)
	home.Trip(4).ScoresAfterStarPass(3)
	if card := home.Scorecard(); card.StarPassTrip != 3 {
		t.Fatalf("the star pass should be recorded once, got %+v", card)
	}
	home.ClearsStarPass()
	bout.Again("clearing an already cleared star pass is harmless", func() { home.ClearsStarPass() })
	card := home.Scorecard()
	want := []engine.TripScore{{}, {BeforeStarPass: 4}, {BeforeStarPass: 2}, {BeforeStarPass: 3}}
	if card.StarPassTrip != 0 || len(card.Trips) != len(want) {
		t.Fatalf("the star pass should be gone, got %+v", card)
	}
	for i := range want {
		if card.Trips[i] != want[i] {
			t.Fatalf("trip %d should credit the original jammer, got %+v", i+1, card.Trips)
		}
	}
	if score := bout.Score(); score.Home != 9 {
		t.Fatalf("clearing the pass should not change the total, got %+v", score)
	}
	home.Trip(3).PassesStar()
	if card := home.Scorecard(); card.StarPassTrip != 3 || card.Trips[3] != (engine.TripScore{AfterStarPass: 3}) {
		t.Fatalf("the real pass should be recordable after the clear, got %+v", card)
	}
}

// JamLine delta: CRG STAR_PASS leaves Lost=false when the opponent already holds Lead; WFTDA 2.2.2/2.2.4 renders any Jammer passing the Star ineligible to earn or hold Lead. Clearing the pass leaves Lost set, as in CRG.
func TestJammerLosesLeadByPassingTheStar(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam := bout.Jam(1, 1)
	bout.StartJam(1_000)
	jam.Home().EarnsLead()
	jam.Home().CompletesTrip(1)
	jam.Home().Trip(2).PassesStar()
	jam.Away().Trip(1).PassesStar()
	home, away := jam.Home().Scorecard(), jam.Away().Scorecard()
	if !home.Lead || !home.Lost || home.DisplayLead() || !away.Lost {
		t.Fatalf("passing the star ends lead eligibility for both teams, got home %+v away %+v", home, away)
	}
	jam.Home().ClearsStarPass()
	if home := jam.Home().Scorecard(); !home.Lost {
		t.Fatalf("clearing the pass should not restore lead by itself, got %+v", home)
	}
	jam.Home().MarksLost(false)
	bout.Again("restoring eligibility after clearing the pass should allow lead", func() { jam.Home().EarnsLead() })

	open := newBout(t, engine.StandardFlatTrackRules())
	openHome := open.Jam(1, 1).Home()
	open.StartJam(1_000)
	openHome.Trip(1).PassesStar()
	if home := openHome.Scorecard(); !home.Lost {
		t.Fatalf("passing on the initial trip while lead is open should end eligibility, got %+v", home)
	}
}

// Ported from CRG ScoreBoard TeamJamImplTests.testRemoveInitialPassAfterStarPass. CRG scores the initial trip through a test-only shortcut; JamLine only scores initial trips in immediate scoring, so this runs in overtime.
func TestScorekeeperRemovesTheInitialTripAfterAStarPass(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	home := bout.StartOvertimeJam().Home()
	home.Trip(1).PassesStar()
	home.Trip(1).ScoresAfterStarPass(2)
	home.CompletesTrip(1)
	home.Trip(2).ScoresAfterStarPass(3)
	if score := bout.Score(); score.Home != 5 {
		t.Fatalf("both trips should score, got %+v", score)
	}
	home.RemovesTrip(1)
	card := home.Scorecard()
	if len(card.Trips) != 1 || card.Trips[0] != (engine.TripScore{AfterStarPass: 3}) || card.StarPassTrip != 1 || bout.Score().Home != 3 {
		t.Fatalf("the remaining trip should renumber and stay after the pass, got %+v and %+v", card, bout.Score())
	}
}

// Ported from CRG ScoreBoard TeamJamImplTests.testRemoveInitialWhenItIsTheOnlyTrip, in overtime for the same reason as the star pass port above.
func TestScorekeeperRemovesTheOnlyTrip(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	home := bout.StartOvertimeJam().Home()
	for range 2 {
		home.Trip(1).Scores(2)
		home.RemovesTrip(1)
		card := home.Scorecard()
		if len(card.Trips) != 1 || card.Trips[0] != (engine.TripScore{}) || bout.Score().Home != 0 {
			t.Fatalf("the only trip should stay with no points, got %+v and %+v", card, bout.Score())
		}
	}
}

// Mirrors CRG ScoreBoard ScoringTripImpl REMOVE and TeamJamImpl.itemRemoved. CRG's loop there has no break, so removing the star pass trip moves the pass to trip 2; JamLine hands it to the following trip as the loop intends, or clears it when none follows.
func TestScorekeeperRemovesAMistakenTrip(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	for trip, points := range []int{1, 2, 3, 4} {
		home.CompletesTrip(trip + 1)
		home.Trip(trip + 2).Scores(points)
	}
	home.Trip(4).PassesStar()
	home.RemovesTrip(4)
	card := home.Scorecard()
	if len(card.Trips) != 4 || card.StarPassTrip != 4 || card.Trips[3] != (engine.TripScore{AfterStarPass: 4}) || bout.Score().Home != 7 {
		t.Fatalf("the following trip should take over the pass, got %+v and %+v", card, bout.Score())
	}
	home.RemovesTrip(2)
	card = home.Scorecard()
	if len(card.Trips) != 3 || card.StarPassTrip != 3 || card.Trips[1] != (engine.TripScore{BeforeStarPass: 2}) || bout.Score().Home != 6 {
		t.Fatalf("later trips should renumber with the pass, got %+v and %+v", card, bout.Score())
	}
	home.RemovesTrip(3)
	card = home.Scorecard()
	if len(card.Trips) != 2 || card.StarPassTrip != 0 || bout.Score().Home != 2 {
		t.Fatalf("removing the last trip should take its pass with it, got %+v and %+v", card, bout.Score())
	}
	bout.Refuses(engine.ErrInvalidTrip, "only recorded trips can be removed", func() { home.RemovesTrip(3) })
	home.Trip(2).Scores(0)
	home.RemovesTrip(1)
	if card := home.Scorecard(); len(card.Trips) != 1 {
		t.Fatalf("a mistaken advance off the initial trip should be removable, got %+v", card)
	}
}

// Mirrors CRG ScoreBoard TeamJam.setupInjuryContinuation: trips before a continuation's first trip belong to the injured jam.
func TestScorekeeperRemovesTheOnlyTripOfAContinuation(t *testing.T) {
	bout := newBout(t, injuryRules())
	bout.StartJam(1_000)
	bout.Jam(1, 1).Home().CompletesTrip(1)
	bout.EndJam(20_000)
	bout.MarksInjuryContinuation(21_000, true)
	bout.StartJam(50_000)
	continued := bout.Jam(1, 2).Home()
	continued.Trip(3).Scores(2)
	bout.Refuses(engine.ErrInvalidTrip, "the injured jam's trips are not on this scorecard", func() { continued.RemovesTrip(2) })
	continued.RemovesTrip(3)
	if card := continued.Scorecard(); len(card.Trips) != 3 || card.Trips[2] != (engine.TripScore{}) || bout.Score().Home != 0 {
		t.Fatalf("the continuation's only trip should stay with no points, got %+v", card)
	}
}
