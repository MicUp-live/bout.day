package contracts

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"jamline/internal/engine"
)

func standardRoster(prefix string, count int) []engine.Skater {
	roster := make([]engine.Skater, count)
	for i := range count {
		roster[i] = engine.Skater{
			ID:        fmt.Sprintf("%s-%d", prefix, i+1),
			Number:    fmt.Sprintf("%d", (i+1)*10),
			Name:      fmt.Sprintf("Skater %s %d", prefix, i+1),
			Captain:   i == 0,
			Alternate: i == 1,
		}
	}
	return roster
}

// Story: WFTDA §1.2, §1.3.1, §1.3.2, §2.2, §2.2.4: rosters enforce <=15 skaters, unique numbers, C/A timeout eligibility, lineup counts, and Box Star-Pass guard.
func TestRosterLimitsCaptainRequestsLineupsAndBoxStarPass(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())

	// Reject > 15 skaters.
	if err := game.SetTeamRoster(engine.Home, standardRoster("h", 16)); !errors.Is(err, engine.ErrRosterLimitExceeded) {
		t.Fatalf("roster > 15 must be rejected, got %v", err)
	}
	// Reject duplicate numbers and >1 Captain.
	dupNum := []engine.Skater{
		{ID: "h1", Number: "10", Captain: true},
		{ID: "h2", Number: "10"},
	}
	if err := game.SetTeamRoster(engine.Home, dupNum); !errors.Is(err, engine.ErrInvalidRoster) {
		t.Fatalf("duplicate jersey number must be rejected, got %v", err)
	}
	twoCaptains := []engine.Skater{
		{ID: "h1", Number: "10", Captain: true},
		{ID: "h2", Number: "20", Captain: true},
	}
	if err := game.SetTeamRoster(engine.Home, twoCaptains); !errors.Is(err, engine.ErrInvalidRoster) {
		t.Fatalf("two captains must be rejected, got %v", err)
	}

	homeRoster := standardRoster("h", 6)
	awayRoster := standardRoster("a", 5)
	must(t, game.SetTeamRoster(engine.Home, homeRoster))
	must(t, game.SetTeamRoster(engine.Away, awayRoster))
	if game.ForfeitWarning(engine.Home) || !game.ForfeitWarning(engine.Away) {
		t.Fatalf("forfeit warning should trigger at <= 5 eligible skaters: home=%v away=%v",
			game.ForfeitWarning(engine.Home), game.ForfeitWarning(engine.Away))
	}
	if got := game.TeamRoster(engine.Home); len(got) != 6 || got[0].ID != "h-1" {
		t.Fatalf("unexpected TeamRoster: %+v", got)
	}

	jam1 := engine.JamID{Period: 1, Number: 1}
	// Invalid lineup counts (>4 blockers) or duplicate skater.
	if err := game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5", "h-6"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("pivot + 4 blockers exceeds 4 total blockers, got %v", err)
	}
	if err := game.SetJamLineup(jam1, engine.Home, "h-1", "h-1", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("duplicate skater in lineup must fail, got %v", err)
	}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "a-1", "", []string{"a-2", "a-3"}))

	must(t, game.StartJam(1_000))
	// Scorekeepers can record Star Pass regardless of PLT/PBT box or lineup lag.
	must(t, game.RecordStarPass(jam1, engine.Away, 1))
	pivotTrip, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	must(t, game.RecordStarPass(jam1, engine.Home, 1))
	must(t, game.EndBoxTrip(5_000, pivotTrip))
	jammerTrip, err := game.StartBoxTrip(6_000, engine.Home, "h-1", 1)
	must(t, err)
	_ = jammerTrip
	must(t, game.EndJam(10_000))

	// Captain/Alternate TTO & OR validation (WFTDA 1.3.1, 1.3.2): h-1 (Captain) is still in Box; h-2 (Alternate) is unpenalized; h-3 is neither C nor A.
	if err := game.StartTeamTimeoutFor(11_000, engine.Home, "h-3"); !errors.Is(err, engine.ErrUnauthorizedRequester) {
		t.Fatalf("non-C/A cannot request TTO, got %v", err)
	}
	if err := game.StartTeamTimeoutFor(11_000, engine.Home, "h-1"); !errors.Is(err, engine.ErrRequesterPenalized) {
		t.Fatalf("penalized Captain cannot request TTO, got %v", err)
	}
	must(t, game.StartOfficialReviewFor(11_000, engine.Home, "h-2"))
	must(t, game.EndTimeout(12_000))
	if err := game.UseOfficialReviewAsTimeoutFor(13_000, engine.Home, "h-2"); !errors.Is(err, engine.ErrNoReviewsRemaining) {
		t.Fatalf("expected ErrNoReviewsRemaining after spending review, got %v", err)
	}
	_ = jammerTrip
}

func TestTimeoutRequesterRejectsExhaustedReviewsAndPenalizedAlternate(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.UseOfficialReviewAsTimeoutFor(12_000, engine.Home, "h-2"))
	must(t, game.EndTimeout(13_000))
	if err := game.StartOfficialReviewFor(14_000, engine.Home, "h-1"); !errors.Is(err, engine.ErrNoReviewsRemaining) {
		t.Fatalf("expected ErrNoReviewsRemaining, got %v", err)
	}
	// Penalize h-1 and h-2, leaving no unpenalized blockers if both h-2 and h-3 were penalized.
	_, err := game.StartBoxTrip(15_000, engine.Home, "h-2", 1)
	must(t, err)
	if err := game.StartTeamTimeoutFor(16_000, engine.Home, "h-2"); !errors.Is(err, engine.ErrRequesterPenalized) {
		t.Fatalf("penalized Alternate cannot request TTO, got %v", err)
	}
	// WFTDA 2.2: cannot field lineup where all blockers are penalized.
	jam2 := engine.JamID{Period: 1, Number: 2}
	if err := game.SetJamLineup(jam2, engine.Home, "h-1", "h-2", nil); !errors.Is(err, engine.ErrNoUnpenalizedBlocker) {
		t.Fatalf("lineup with no unpenalized blocker must fail, got %v", err)
	}
	must(t, game.StartTeamTimeoutFor(17_000, engine.Home, "h-1"))
}

// Story: WFTDA 2025 penalty codes (incl. 4.1.5), 7-penalty foul-out, HR safety removal (5.1), 2025 §4.5 beside-Box standing queue, and §5.4 Captain-served penalties.
func TestPenaltyCodesFoulOutSafetyRemovalAndBesideBoxQueue(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.StartJam(1_000))

	codes := []string{"B", "A", "L", "E", "F", "H", "X", "D", "M", "P", "C", "N", "I", "G", "U", "4.1.5"}
	verifyPenaltyGuardsAndCaptainServed(t, game, jam1)
	b1, b3 := verifyMidJamFoulOutAndCodes(t, game, jam1, codes)
	verifyStandingPromotionSafetyAndSub(t, game, b1, b3)
}

func verifyPenaltyGuardsAndCaptainServed(t *testing.T, game *engine.Game, jam1 engine.JamID) {
	t.Helper()
	if _, err := game.RecordPenalty(1_500, engine.Home, "h-2", "Z", jam1, false); !errors.Is(err, engine.ErrInvalidPenaltyCode) {
		t.Fatalf("unknown penalty code must be rejected, got %v", err)
	}
	if _, err := game.RecordPenalty(999, engine.Home, "h-2", "B", jam1, false); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale RecordPenalty must fail, got %v", err)
	}
	if _, err := game.RecordPenalty(1_600, engine.Home, "h-2", "N", jam1, true); !errors.Is(err, engine.ErrInvalidPenaltyTarget) {
		t.Fatalf("non-captain cannot receive captain-served penalty, got %v", err)
	}
	if _, err := game.RecordPenalty(1_700, engine.Home, "h-1", "N", jam1, true); err != nil {
		t.Fatalf("captain-served penalty should succeed, got %v", err)
	}
}

func verifyMidJamFoulOutAndCodes(t *testing.T, game *engine.Game, jam1 engine.JamID, codes []string) (engine.BoxTripID, engine.BoxTripID) {
	t.Helper()
	b1, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	_, err = game.StartBoxTrip(2_500, engine.Home, "h-3", 1)
	must(t, err)
	for i := range 7 {
		_, err := game.RecordPenalty(3_000+int64(i)*100, engine.Home, "h-4", codes[i], jam1, false)
		must(t, err)
	}
	if !game.TeamRoster(engine.Home)[3].FouledOut {
		t.Fatal("7th penalty must foul out h-4")
	}
	b3, err := game.StartBoxTrip(4_000, engine.Home, "h-4", 1)
	must(t, err)
	trip3, _ := game.BoxTrip(4_000, b3)
	if !trip3.InQueue || !trip3.RemovedFromPlay || !trip3.StandingBesideBox || trip3.Served.Running {
		t.Fatalf("mid-Jam fouled-out 3rd blocker should stand beside Box InQueue, got %+v", trip3)
	}
	if !slices.Equal(trip3.PenaltyCodes, []string{"B"}) {
		t.Fatalf("expected linked penalty code on box trip, got %+v", trip3.PenaltyCodes)
	}
	for i, code := range codes[7:] {
		target := "h-5"
		if i >= 5 {
			target = "h-6"
		}
		if _, err := game.RecordPenalty(4_100+int64(i)*10, engine.Home, target, code, jam1, false); err != nil {
			t.Fatalf("valid penalty code %q failed: %v", code, err)
		}
	}
	if got := game.SkaterPenalties(engine.Home); len(got) != 17 {
		t.Fatalf("expected 17 penalty records, got %d", len(got))
	}
	return b1, b3
}

func verifyStandingPromotionSafetyAndSub(t *testing.T, game *engine.Game, b1, b3 engine.BoxTripID) {
	t.Helper()
	must(t, game.SetBoxTripStanding(10_000, b1, true))
	if t1, _ := game.BoxTrip(10_000, b1); !t1.TimingStopped || t1.Served.Running {
		t.Fatalf("standing with >10s left must stop timing, got %+v", t1)
	}
	must(t, game.SetBoxTripStanding(12_000, b1, false))
	must(t, game.SetBoxTripTimingStopped(13_000, b1, true))
	must(t, game.SetBoxTripStanding(14_000, b1, false))
	if t1, _ := game.BoxTrip(14_000, b1); !t1.TimingStopped {
		t.Fatalf("manualStop must stay active after standing violation clears, got %+v", t1)
	}
	must(t, game.SetBoxTripTimingStopped(15_000, b1, false))
	must(t, game.SetBoxTripStanding(26_000, b1, true))
	t1, _ := game.BoxTrip(26_000, b1)
	trip3, _ := game.BoxTrip(26_000, b3)
	if t1.TimingStopped || !t1.Standing || trip3.InQueue || trip3.StandingBesideBox || !trip3.Served.Running {
		t.Fatalf("legal standing in final 10s must keep timing running and promote h-4, got b1=%+v b3=%+v", t1, trip3)
	}

	must(t, game.RemoveSkaterFromPlay(27_000, engine.Home, "h-6", "safety"))
	if !game.TeamRoster(engine.Home)[5].SafetyRemoved || !game.ForfeitWarning(engine.Home) {
		t.Fatalf("safety removal should mark SafetyRemoved and trigger ForfeitWarning at 5 eligible skaters")
	}
	if err := game.RemoveSkaterFromPlay(26_999, engine.Home, "h-7", "expulsion"); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale RemoveSkaterFromPlay must fail, got %v", err)
	}
	if err := game.RemoveSkaterFromPlay(28_000, engine.Home, "h-7", "unknown"); !errors.Is(err, engine.ErrInvalidRemovalReason) {
		t.Fatalf("invalid removal reason must fail, got %v", err)
	}
	must(t, game.EndJam(30_000))
	if err := game.SubstituteBoxTrip(30_500, b3, "h-4"); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("cannot substitute with same skater, got %v", err)
	}
	must(t, game.SubstituteBoxTrip(31_000, b3, "h-7"))
	if subTrip, _ := game.BoxTrip(31_000, b3); subTrip.SubstitutedBy != "h-7" {
		t.Fatalf("expected SubstitutedBy=h-7, got %+v", subTrip)
	}
	if _, err := game.StartBoxTrip(32_000, engine.Home, "h-7", 1); !errors.Is(err, engine.ErrSkaterAlreadyInBox) {
		t.Fatalf("active substitute cannot open another trip, got %v", err)
	}
}

// Story: WFTDA §4.4.2 Two-Jammer shortening/swap (mid-jam, stacked, between-jam deferral + ClockUndo) and solo-Jammer Jam end; §5.4 sole-Blocker deferral.
func TestTwoJammerSwapBetweenJamDeferralSoloJammerAndSoleBlocker(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1", "hB2"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1", "aB2"}))
	must(t, game.StartJam(1_000))

	verifyMidJamSwapAndSoleBlocker(t, game)
	verifyBetweenJamSwapDeferralAndUndo(t, game)
	verifySoloJammerAutoEnd(t)
}

func verifyMidJamSwapAndSoleBlocker(t *testing.T, game *engine.Game) {
	t.Helper()
	hjTrip, err := game.StartBoxTrip(2_000, engine.Home, "hJ", 1)
	must(t, err)
	ajTrip, err := game.StartBoxTrip(12_000, engine.Away, "aJ", 1)
	must(t, err)
	hj, _ := game.BoxTrip(12_000, hjTrip)
	aj, _ := game.BoxTrip(12_000, ajTrip)
	if !hj.Ended || hj.Served.BaseMs != 10_000 || aj.Ended || aj.ShortenedToMs != 10_000 || aj.DurationMs != 10_000 {
		t.Fatalf("mid-jam swap failed: hJ=%+v aJ=%+v", hj, aj)
	}
	must(t, game.AddBoxTripPenalty(15_000, ajTrip))
	if aj, _ = game.BoxTrip(15_000, ajTrip); aj.DurationMs != 40_000 || aj.RemainingMs(15_000) != 37_000 {
		t.Fatalf("stacked penalty should add 30s to ShortenedToMs, got %+v", aj)
	}
	must(t, game.RemoveBoxTripPenalty(16_000, ajTrip))
	if aj, _ = game.BoxTrip(16_000, ajTrip); aj.DurationMs != 10_000 || aj.RemainingMs(16_000) != 6_000 {
		t.Fatalf("removing stacked penalty should restore ShortenedToMs, got %+v", aj)
	}
	must(t, game.EndBoxTrip(17_000, ajTrip))

	hb1, err := game.StartBoxTrip(18_000, engine.Home, "hB1", 1)
	must(t, err)
	hb2, err := game.StartBoxTrip(19_000, engine.Home, "hB2", 1)
	must(t, err)
	if t2, _ := game.BoxTrip(19_000, hb2); !t2.InQueue || t2.Served.Running {
		t.Fatalf("sole active blocker must be queued instead of leaving 0 blockers on track, got %+v", t2)
	}
	must(t, game.EndBoxTrip(21_000, hb1))
	if t2, _ := game.BoxTrip(21_000, hb2); t2.InQueue || !t2.Served.Running {
		t.Fatalf("returning blocker must promote queued sole blocker, got %+v", t2)
	}
	must(t, game.EndBoxTrip(22_000, hb2))
}

func verifyBetweenJamSwapDeferralAndUndo(t *testing.T, game *engine.Game) {
	t.Helper()
	hj2, err := game.StartBoxTrip(23_000, engine.Home, "hJ", 1)
	must(t, err)
	must(t, game.EndJam(30_000))
	aj2, err := game.StartBoxTrip(35_000, engine.Away, "aJ", 1)
	must(t, err)
	if tH, _ := game.BoxTrip(35_000, hj2); tH.Ended {
		t.Fatalf("between-jam second jammer must defer swap until next jam start, got %+v", tH)
	}
	if tA, _ := game.BoxTrip(35_000, aj2); tA.Ended || tA.Served.Running {
		t.Fatalf("between-jam second jammer must wait until next jam start, got %+v", tA)
	}
	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetJamLineup(jam2, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam2, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(60_000))
	tH, _ := game.BoxTrip(60_000, hj2)
	tA, _ := game.BoxTrip(60_000, aj2)
	if !tH.Ended || tA.Ended || tA.ShortenedToMs != 7_000 || !tA.Served.Running {
		t.Fatalf("StartJam must execute deferred swap, got hJ=%+v aJ=%+v", tH, tA)
	}
	must(t, game.ClockUndo(61_000))
	tH, _ = game.BoxTrip(61_000, hj2)
	tA, _ = game.BoxTrip(61_000, aj2)
	if tH.Ended || tA.Ended || tA.ShortenedToMs != 0 || tA.DurationMs != 30_000 || tH.Served.Running || tA.Served.Running {
		t.Fatalf("ClockUndo of StartJam must reverse deferred jammer swap, got hJ=%+v aJ=%+v", tH, tA)
	}
}

func verifySoloJammerAutoEnd(t *testing.T) {
	t.Helper()
	solo := newGame(t, engine.StandardFlatTrackRules())
	sJam := engine.JamID{Period: 1, Number: 1}
	must(t, solo.SetJamLineup(sJam, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, solo.SetJamLineup(sJam, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, solo.StartJam(1_000))
	must(t, solo.RemoveSkaterFromPlay(2_000, engine.Away, "aJ", "safety"))
	if _, err := solo.StartBoxTrip(3_000, engine.Home, "hJ", 1); err != nil {
		t.Fatalf("solo jammer box trip failed: %v", err)
	}
	if st := solo.State(); st.Phase != engine.PhaseLineup {
		t.Fatalf("seating a Jammer with no opposing Jammer must end the Jam immediately, got %+v", st)
	}
}

// Story: WFTDA §1.2 skater-level 3-Jam injury sit-out carries across halftime, 2nd-in-period removal resets at Period 2, and ClockUndo reverses RecordSkaterInjury.
func TestSkaterInjuryThreeJamSitOutHalftimeCarryoverAndUndo(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 200_000
	game := newGame(t, rules)
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
	must(t, game.StartJam(1_000))

	// Stale & non-stopping checks.
	if err := game.RecordSkaterInjury(500, jam1, engine.Home, "h-3", true); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale RecordSkaterInjury must fail, got %v", err)
	}
	must(t, game.RecordSkaterInjury(2_000, jam1, engine.Home, "h-3", false))
	if game.TeamRoster(engine.Home)[2].InjurySitOut != 0 {
		t.Fatal("non-flow-altering injury must not trigger 3-jam sit-out")
	}

	// Flow-altering injury stops Jam 1 and sets 3-jam sit-out; ClockUndo reverses both.
	must(t, game.RecordSkaterInjury(5_000, jam1, engine.Home, "h-3", true))
	if st := game.State(); st.Phase != engine.PhaseLineup {
		t.Fatalf("jam-stopping injury should end jam, got %+v", st)
	}
	if sk := game.TeamRoster(engine.Home)[2]; sk.InjurySitOut != 3 || sk.PeriodInjuries != 1 {
		t.Fatalf("expected InjurySitOut=3 PeriodInjuries=1, got %+v", sk)
	}
	must(t, game.ClockUndo(6_000))
	if st, sk := game.State(), game.TeamRoster(engine.Home)[2]; st.Phase != engine.PhaseJam || sk.InjurySitOut != 0 || sk.PeriodInjuries != 0 {
		t.Fatalf("ClockUndo must resume jam and revert skater injury state, got state=%+v sk=%+v", st, sk)
	}

	// Re-record flow-altering injury in Jam 1, then play Jam 1.2 (last of Period 1) and Period 2 Jam 1..3.
	must(t, game.RecordSkaterInjury(7_000, jam1, engine.Home, "h-3", true))
	jam12 := engine.JamID{Period: 1, Number: 2}
	if err := game.SetJamLineup(jam12, engine.Home, "h-1", "h-2", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("injured skater must be ineligible for Jam 1.2, got %v", err)
	}
	must(t, game.StartJam(37_000))
	must(t, game.EndJam(155_000))
	// Jam 1.2 (120s) + Jam 1.3 (23s) expire Period 1 so InjurySitOut=1 carries across halftime.
	if sk := game.TeamRoster(engine.Home)[2]; sk.InjurySitOut != 2 {
		t.Fatalf("expected InjurySitOut=2 after Jam 1.2, got %+v", sk)
	}
	must(t, game.StartJam(187_000))
	must(t, game.EndJam(210_000)) // Ends Period 1 (Jam 1.3 -> InjurySitOut == 1).
	if sk := game.TeamRoster(engine.Home)[2]; sk.InjurySitOut != 1 {
		t.Fatalf("expected InjurySitOut=1 carrying into halftime, got %+v", sk)
	}
	jam21 := engine.JamID{Period: 2, Number: 1}
	if err := game.SetJamLineup(jam21, engine.Home, "h-1", "h-2", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("sit-out must carry across halftime into Period 2, got %v", err)
	}
	must(t, game.StartJam(240_000))
	must(t, game.EndJam(245_000)) // InjurySitOut == 0
	if sk := game.TeamRoster(engine.Home)[2]; sk.InjurySitOut != 0 || sk.PeriodInjuries != 0 {
		t.Fatalf("after 3 jams sit-out and period reset, expected 0/0, got %+v", sk)
	}

	// Same-period 2nd flow-altering injury bars skater for rest of Period 2 even after 3 jams.
	jam22 := engine.JamID{Period: 2, Number: 2}
	must(t, game.SetJamLineup(jam22, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(275_000))
	must(t, game.RecordSkaterInjury(277_000, jam22, engine.Home, "h-3", true))
	// Play 3 short jams (Jam 2.3, 2.4, 2.5) -> InjurySitOut reaches 0, then 2nd injury in Period 2 bars rest of Period 2.
	next := playJams(t, game, 3, 307_000)
	jam26 := engine.JamID{Period: 2, Number: 6}
	must(t, game.SetJamLineup(jam26, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(next))
	must(t, game.RecordSkaterInjury(next+2_000, jam26, engine.Home, "h-3", true))
	sk := game.TeamRoster(engine.Home)[2]
	if sk.PeriodInjuries != 2 || sk.RemovedPeriod != 2 || sk.Eligible(2) {
		t.Fatalf("2nd flow-altering injury in Period 2 must bar skater for rest of Period 2, got %+v", sk)
	}
}

// Story: WFTDA §4.4.2 Two-Jammer swap on a multi-penalty existing Jammer preserves shortened time across Add/RemoveBoxTripPenalty and reverses cleanly on ClockUndo(StartJam).
func TestMultiPenaltyJammerSwapUndoAndPenaltyAdjustment(t *testing.T) {
	// Case A: Deferred swap at StartJam with 2-penalty existing Jammer + ClockUndo(StartJam).
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1", "hB2"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1", "aB2"}))
	must(t, game.StartJam(1_000))

	hjTrip, err := game.StartBoxTrip(2_000, engine.Home, "hJ", 2)
	must(t, err)
	must(t, game.EndJam(12_000)) // hJ served 10s of 60s (50s remaining).
	ajTrip, err := game.StartBoxTrip(15_000, engine.Away, "aJ", 1)
	must(t, err)

	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetJamLineup(jam2, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam2, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(42_000))

	hj, _ := game.BoxTrip(42_000, hjTrip)
	aj, _ := game.BoxTrip(42_000, ajTrip)
	if hj.DurationMs != 40_000 || hj.ShortenedToMs != 10_000 || aj.DurationMs != 10_000 || aj.ShortenedToMs != 10_000 {
		t.Fatalf("deferred multi-penalty swap failed: hJ=%+v aJ=%+v", hj, aj)
	}

	must(t, game.ClockUndo(43_000))
	hj, _ = game.BoxTrip(43_000, hjTrip)
	aj, _ = game.BoxTrip(43_000, ajTrip)
	if hj.DurationMs != 60_000 || hj.ShortenedToMs != 0 || hj.RemainingMs(43_000) != 50_000 ||
		aj.DurationMs != 30_000 || aj.ShortenedToMs != 0 || aj.RemainingMs(43_000) != 30_000 {
		t.Fatalf("ClockUndo(StartJam) must restore both multi-penalty existing and incoming Jammer trips, got hJ=%+v aJ=%+v", hj, aj)
	}

	// Case B: Mid-Jam 2-penalty swap + Add/RemoveBoxTripPenalty preserves shortened first penalty.
	mid := newGame(t, engine.StandardFlatTrackRules())
	must(t, mid.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1", "hB2"}))
	must(t, mid.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1", "aB2"}))
	must(t, mid.StartJam(1_000))

	h2, err := mid.StartBoxTrip(2_000, engine.Home, "hJ", 2)
	must(t, err)
	_, err = mid.StartBoxTrip(12_000, engine.Away, "aJ", 1) // hJ served 10s -> reduced to 40s.
	must(t, err)
	if got, _ := mid.BoxTrip(12_000, h2); got.DurationMs != 40_000 {
		t.Fatalf("expected 40s duration after 2-penalty swap, got %+v", got)
	}
	must(t, mid.AddBoxTripPenalty(13_000, h2))
	if got, _ := mid.BoxTrip(13_000, h2); got.DurationMs != 70_000 || got.RemainingMs(13_000) != 59_000 {
		t.Fatalf("AddBoxTripPenalty must add 30s to shortened 40s trip (->70s), got %+v", got)
	}
	must(t, mid.RemoveBoxTripPenalty(14_000, h2))
	must(t, mid.RemoveBoxTripPenalty(14_000, h2))
	if got, _ := mid.BoxTrip(14_000, h2); !got.Ended || got.DurationMs != 10_000 || got.RemainingMs(14_000) != 0 {
		t.Fatalf("RemoveBoxTripPenalty down to 1 penalty must preserve 10s shortened first penalty and release immediately, got %+v", got)
	}
}

func setupThreeQueuedBlockers(t *testing.T) (*engine.Game, engine.BoxTripID, engine.BoxTripID, engine.BoxTripID) {
	t.Helper()
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.StartJam(1_000))

	b1, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	b2, err := game.StartBoxTrip(3_000, engine.Home, "h-3", 1)
	must(t, err)
	b3, err := game.StartBoxTrip(4_000, engine.Home, "h-4", 1)
	must(t, err)
	return game, b1, b2, b3
}

// Story: WFTDA §4.4 / §4.4.1 standing Blocker with < 2 seats stops timing if AddBoxTripPenalty exceeds 10s, and with >= 2 seats transitions to queue and promotes when a seat opens.
func TestStandingCueViolationOnAddPenaltyAndTwoSeatCapOnSitDown(t *testing.T) {
	// (a) With < 2 other seats occupied, AddBoxTripPenalty pushing standing Blocker >10s causes a standing violation and stops timing.
	gLow := newGame(t, engine.StandardFlatTrackRules())
	must(t, gLow.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	j1 := engine.JamID{Period: 1, Number: 1}
	must(t, gLow.SetJamLineup(j1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
	must(t, gLow.StartJam(1_000))
	lowB1, err := gLow.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	must(t, gLow.SetBoxTripStanding(23_000, lowB1, true))
	must(t, gLow.AddBoxTripPenalty(24_000, lowB1))
	lowT1, _ := gLow.BoxTrip(26_000, lowB1)
	if !lowT1.Standing || lowT1.InQueue || !lowT1.TimingStopped || lowT1.Served.Running || lowT1.RemainingMs(26_000) != 38_000 {
		t.Fatalf("with < 2 seats occupied, AddBoxTripPenalty >10s must stop timing while Standing, got %+v", lowT1)
	}
	must(t, gLow.SetBoxTripStanding(27_000, lowB1, false))
	if lowT1, _ = gLow.BoxTrip(27_000, lowB1); lowT1.Standing || lowT1.TimingStopped || !lowT1.Served.Running {
		t.Fatalf("sitting back down with < 2 seats must resume timing, got %+v", lowT1)
	}

	// (b) With >= 2 other seats occupied (seat was taken by b3), AddBoxTripPenalty queues b1 and promotes when a seat opens.
	game, b1, b2, b3 := setupThreeQueuedBlockers(t)
	if t3, _ := game.BoxTrip(4_000, b3); !t3.InQueue {
		t.Fatalf("3rd Blocker must enter queue, got %+v", t3)
	}

	// Stand at 9s remaining -> opens seat and promotes b3.
	must(t, game.SetBoxTripStanding(23_000, b1, true))
	t3, _ := game.BoxTrip(23_000, b3)
	if t3.InQueue || !t3.Served.Running {
		t.Fatalf("standing in final 10s must promote b3, got %+v", t3)
	}

	// Sitting back down while b2 and b3 occupy both seats must be rejected.
	if err := game.SetBoxTripStanding(24_000, b1, false); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("sitting down with 2 seats occupied must fail, got %v", err)
	}

	// Adding a penalty jumps remaining time to 38s (>10s) while b2 & b3 hold both seats -> b1 transitions to InQueue (<= 2 seats occupied).
	must(t, game.AddBoxTripPenalty(24_000, b1))
	t1, _ := game.BoxTrip(28_000, b1)
	if !t1.InQueue || t1.Standing || t1.TimingStopped || t1.Served.Running || t1.RemainingMs(28_000) != 38_000 {
		t.Fatalf("AddBoxTripPenalty with taken seat must queue b1 cleanly, got %+v", t1)
	}
	if err := game.SetBoxTripStanding(28_000, b1, false); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("queued b1 cannot sit down directly, got %v", err)
	}

	// Once b2 exits, queued b1 promotes into the open seat and resumes timing.
	must(t, game.EndBoxTrip(29_000, b2))
	t1, _ = game.BoxTrip(30_000, b1)
	if t1.InQueue || t1.Standing || t1.TimingStopped || !t1.Served.Running {
		t.Fatalf("b1 should promote and resume timing once b2 vacated a seat, got %+v", t1)
	}
}

// Story: WFTDA §4.4.3 / §4.5 / §5.1 RecordPenalty and RemoveSkaterFromPlay target the active SubstitutedBy skater on an open BoxTrip.
func TestSubstituteSkaterReceivesPenaltiesAndRemovalOnOpenBoxTrip(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 8)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.StartJam(1_000))

	_, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	_, err = game.StartBoxTrip(2_500, engine.Home, "h-3", 1)
	must(t, err)
	b3, err := game.StartBoxTrip(3_000, engine.Home, "h-4", 2)
	must(t, err)
	must(t, game.RemoveSkaterFromPlay(4_000, engine.Home, "h-4", "expulsion"))
	must(t, game.EndJam(10_000))

	// Between Jams, h-8 substitutes into queued b3; clearing RemovedFromPlay/StandingBesideBox for the eligible substitute.
	must(t, game.SubstituteBoxTrip(11_000, b3, "h-8"))
	trip, _ := game.BoxTrip(11_000, b3)
	if trip.SubstitutedBy != "h-8" || trip.RemovedFromPlay || trip.StandingBesideBox {
		t.Fatalf("substitute must be active and not marked removed, got %+v", trip)
	}

	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetJamLineup(jam2, engine.Home, "h-1", "h-2", []string{"h-3", "h-5", "h-8"}))
	must(t, game.StartJam(40_000))

	// Penalty recorded for substitute h-8 attaches to b3, and removal marks b3 RemovedFromPlay + StandingBesideBox (since b3 is still InQueue mid-Jam).
	if _, err := game.RecordPenalty(41_000, engine.Home, "h-8", "B", jam2, false); err != nil {
		t.Fatalf("RecordPenalty for substitute failed: %v", err)
	}
	must(t, game.RemoveSkaterFromPlay(42_000, engine.Home, "h-8", "expulsion"))
	trip, _ = game.BoxTrip(42_000, b3)
	if !slices.Equal(trip.PenaltyCodes, []string{"B"}) || !trip.RemovedFromPlay || !trip.StandingBesideBox {
		t.Fatalf("penalty and removal on substitute must update substituted BoxTrip, got %+v", trip)
	}
}

// Story: WFTDA §5.4 / C5.4.A Captain serving a RoleBlocker penalty cannot be fielded as JammerID until the BoxTrip ends, and ClockUndo preserves FoulOut state.
func TestCaptainServedRoleBlockerGuardAndUndoFoulOutConsistency(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
	must(t, game.StartJam(1_000))

	// Captain h-1 receives a captainServed penalty while skating as Jammer in Jam 1, then serves it mid-Jam -> RoleBlocker (no Jammer swap/solo end).
	if _, err := game.RecordPenalty(2_000, engine.Home, "h-1", "M", jam1, true); err != nil {
		t.Fatalf("RecordPenalty captainServed failed: %v", err)
	}
	capTrip, err := game.StartBoxTrip(3_000, engine.Home, "h-1", 1)
	must(t, err)
	if trip, _ := game.BoxTrip(3_000, capTrip); trip.Role != engine.RoleBlocker {
		t.Fatalf("mid-Jam StartBoxTrip for deferred captainServed penalty must assign RoleBlocker, got %+v", trip)
	}
	must(t, game.EndJam(10_000))

	// In Jam 2, Captain still has an open RoleBlocker BoxTrip and cannot be lined up as JammerID.
	jam2 := engine.JamID{Period: 1, Number: 2}
	if err := game.SetJamLineup(jam2, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("Captain with open RoleBlocker trip must not be fielded as JammerID, got %v", err)
	}
	must(t, game.SetJamLineup(jam2, engine.Home, "h-5", "h-2", []string{"h-1", "h-3"}))

	// Also verify FoulOut recorded after StartJam survives ClockUndo(StartJam) consistently with SkaterPenalties.
	for i := range 6 {
		_, err := game.RecordPenalty(11_000+int64(i)*100, engine.Home, "h-6", "B", jam1, false)
		must(t, err)
	}
	must(t, game.StartJam(40_000))
	if _, err := game.RecordPenalty(41_000, engine.Home, "h-6", "B", jam1, false); err != nil {
		t.Fatalf("7th penalty failed: %v", err)
	}
	must(t, game.ClockUndo(42_000))
	if !game.TeamRoster(engine.Home)[5].FouledOut {
		t.Fatal("ClockUndo(StartJam) must preserve FouledOut consistent with 7 recorded penalties")
	}
}

// Story: WFTDA §4.5 + §5.4 removed sole Blocker seats immediately when a Box seat is open, RemoveBoxTripPenalty trims linked codes, late RecordPenalty links ended trips, and non-skater Captain box trips do not count toward foul-out.
func TestWFTDAG01RemovedSoleBlockerPenaltySyncAndCaptainExpulsion(t *testing.T) {
	verifyRemovedSoleBlockerPlacement(t)
	verifyCaptainNonSkaterTripAndPenaltySync(t)
}

func verifyRemovedSoleBlockerPlacement(t *testing.T) {
	t.Helper()
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(1_000))

	b2, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
	must(t, err)
	must(t, game.RemoveSkaterFromPlay(3_000, engine.Home, "h-3", "expulsion"))
	b3, err := game.StartBoxTrip(4_000, engine.Home, "h-3", 1)
	must(t, err)
	if t3, _ := game.BoxTrip(4_000, b3); !t3.RemovedFromPlay || t3.InQueue || t3.StandingBesideBox || !t3.Served.Running {
		t.Fatalf("removed sole active Blocker with open Box seat must sit immediately, got %+v", t3)
	}
	must(t, game.EndBoxTrip(5_000, b2))
	must(t, game.EndBoxTrip(5_000, b3))
	must(t, game.EndJam(10_000))

	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetJamLineup(jam2, engine.Home, "h-1", "h-4", []string{"h-5"}))
	must(t, game.StartJam(40_000))
	b4, err := game.StartBoxTrip(41_000, engine.Home, "h-4", 1)
	must(t, err)
	b5, err := game.StartBoxTrip(42_000, engine.Home, "h-5", 1)
	must(t, err)
	if t5, _ := game.BoxTrip(42_000, b5); !t5.InQueue {
		t.Fatalf("sole active Blocker must queue initially, got %+v", t5)
	}
	must(t, game.RemoveSkaterFromPlay(43_000, engine.Home, "h-5", "safety"))
	if t5, _ := game.BoxTrip(43_000, b5); !t5.RemovedFromPlay || t5.InQueue || t5.StandingBesideBox || !t5.Served.Running {
		t.Fatalf("removing queued sole Blocker with open seat must promote immediately, got %+v", t5)
	}
	must(t, game.EndBoxTrip(44_000, b4))
	must(t, game.EndBoxTrip(44_000, b5))
	must(t, game.EndJam(45_000))

	jam3 := engine.JamID{Period: 1, Number: 3}
	must(t, game.SetJamLineup(jam3, engine.Home, "h-1", "h-2", []string{"h-4", "h-6", "h-7"}))
	must(t, game.StartJam(75_000))
	_, err = game.StartBoxTrip(76_000, engine.Home, "h-2", 1)
	must(t, err)
	_, err = game.StartBoxTrip(77_000, engine.Home, "h-4", 1)
	must(t, err)
	b6, err := game.StartBoxTrip(78_000, engine.Home, "h-6", 1)
	must(t, err)
	must(t, game.RemoveSkaterFromPlay(79_000, engine.Home, "h-6", "expulsion"))
	if t6, _ := game.BoxTrip(79_000, b6); !t6.RemovedFromPlay || !t6.InQueue || !t6.StandingBesideBox || t6.Served.Running {
		t.Fatalf("already-queued skater removed mid-Jam with full box must stand beside Box, got %+v", t6)
	}
}

func verifyCaptainNonSkaterTripAndPenaltySync(t *testing.T) {
	t.Helper()
	g2 := newGame(t, engine.StandardFlatTrackRules())
	must(t, g2.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	j1 := engine.JamID{Period: 1, Number: 1}
	must(t, g2.SetJamLineup(j1, engine.Home, "h-2", "", []string{"h-1", "h-3", "h-4"}))
	must(t, g2.StartJam(1_000))
	capTripID, err := g2.StartBoxTrip(2_000, engine.Home, "h-1", 1)
	must(t, err)
	if capTrip, _ := g2.BoxTrip(2_000, capTripID); capTrip.Role != engine.RoleBlocker {
		t.Fatalf("Captain serving as Blocker expected RoleBlocker, got %+v", capTrip)
	}
	if len(g2.SkaterPenalties(engine.Home)) != 0 || g2.TeamRoster(engine.Home)[0].FouledOut {
		t.Fatal("non-skater expulsion box trip must not add SkaterPenalties or foul out Captain")
	}
	for i := range 6 {
		_, err := g2.RecordPenalty(3_000+int64(i)*10, engine.Home, "h-1", "B", j1, false)
		must(t, err)
	}
	if g2.TeamRoster(engine.Home)[0].FouledOut || len(g2.SkaterPenalties(engine.Home)) != 6 {
		t.Fatal("Captain with 6 recorded penalties plus 1 unrecorded team-staff trip must not foul out")
	}

	pB, err := g2.RecordPenalty(4_000, engine.Home, "h-3", "B", j1, false)
	must(t, err)
	pA, err := g2.RecordPenalty(4_100, engine.Home, "h-3", "A", j1, false)
	must(t, err)
	tripH3, err := g2.StartBoxTrip(5_000, engine.Home, "h-3", 2)
	must(t, err)
	must(t, g2.RemoveBoxTripPenalty(6_000, tripH3))
	gotH3, _ := g2.BoxTrip(6_000, tripH3)
	if gotH3.Penalties != 1 || !slices.Equal(gotH3.PenaltyCodes, []string{"B"}) {
		t.Fatalf("RemoveBoxTripPenalty must trim PenaltyCodes, got %+v", gotH3)
	}
	for _, rec := range g2.SkaterPenalties(engine.Home) {
		if rec.ID == pB && rec.BoxTripID != tripH3 {
			t.Fatalf("kept penalty %d must remain linked to trip %d, got %d", pB, tripH3, rec.BoxTripID)
		}
		if rec.ID == pA && rec.BoxTripID != 0 {
			t.Fatalf("detached penalty %d must have BoxTripID cleared, got %d", pA, rec.BoxTripID)
		}
	}

	tripH4, err := g2.StartBoxTrip(7_000, engine.Home, "h-4", 1)
	must(t, err)
	must(t, g2.EndBoxTrip(8_000, tripH4))
	pL, err := g2.RecordPenalty(9_000, engine.Home, "h-4", "L", j1, false)
	must(t, err)
	if ended, _ := g2.BoxTrip(9_000, tripH4); !slices.Equal(ended.PenaltyCodes, []string{"L"}) {
		t.Fatalf("late RecordPenalty must link to ended trip in same jam, got %+v", ended)
	}
	var linkedLate bool
	for _, rec := range g2.SkaterPenalties(engine.Home) {
		if rec.ID == pL && rec.BoxTripID == tripH4 {
			linkedLate = true
		}
	}
	if !linkedLate {
		t.Fatal("late RecordPenalty record must carry BoxTripID of ended trip")
	}
}

// Story: WFTDA §4.4 / §4.4.1 failing to stand in the final 10s stops timing, and BoxTrip expiry in settleBoxTrips promotes a queued Blocker.
func TestWFTDAG02FailToStandStopsTimingAndExpiryPromotesQueuedBlocker(t *testing.T) {
	game, b1, b2, b3 := setupThreeQueuedBlockers(t)

	// At 23s, b1 has 9s remaining (<= 10s); failing to stand stops timing.
	must(t, game.SetBoxTripStanding(23_000, b1, false))
	t1, _ := game.BoxTrip(25_000, b1)
	if !t1.TimingStopped || t1.Served.Running || t1.RemainingMs(25_000) != 9_000 {
		t.Fatalf("failing to stand in final 10s must stop timing, got %+v", t1)
	}

	// b2 expires at 33s; settleBoxTrips ends b2 and promotes queued b3 at 33s.
	t2, _ := game.BoxTrip(34_000, b2)
	t3, _ := game.BoxTrip(34_000, b3)
	if !t2.Ended || !t2.EndedAtExpiry || t3.InQueue || !t3.Served.Running || t3.Served.StartedAtServerMs != 33_000 {
		t.Fatalf("b2 expiry at 33s must promote queued b3, got b2=%+v b3=%+v", t2, t3)
	}
	must(t, game.EndJam(35_000))
	if t3, _ = game.BoxTrip(35_000, b3); t3.InQueue || t3.Served.BaseMs != 2_000 {
		t.Fatalf("EndJam settle must record 2s served on promoted b3, got %+v", t3)
	}
}

// Story: WFTDA §4.4.2 2v2 multi-penalty Jammer swap, simultaneous Jammer sit (mid-Jam and between Jams), and 2nd swap on an already-shortened 1-penalty Jammer.
func TestWFTDAG03TwoJammerMultiPenaltySwapSimultaneousSitAndSecondSwap(t *testing.T) {
	// (a) 2-penalty vs 2-penalty swap releases existing immediately and shortens incoming to served time.
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(1_000))

	hj1, err := game.StartBoxTrip(2_000, engine.Home, "hJ", 2)
	must(t, err)
	aj1, err := game.StartBoxTrip(12_000, engine.Away, "aJ", 2)
	must(t, err)
	tH, _ := game.BoxTrip(12_000, hj1)
	tA, _ := game.BoxTrip(12_000, aj1)
	if !tH.Ended || tH.DurationMs != 10_000 || tH.RemainingMs(12_000) != 0 ||
		tA.Ended || tA.DurationMs != 10_000 || tA.ShortenedToMs != 10_000 || !tA.Served.Running {
		t.Fatalf("2v2 swap must release existing and shorten incoming to 10s, got hJ=%+v aJ=%+v", tH, tA)
	}
	must(t, game.EndBoxTrip(13_000, aj1))

	// (b) Simultaneous Jammer sit: mid-Jam releases both immediately; between-Jams defers both releases to Jam 2 start.
	hjSim, err := game.StartBoxTrip(20_000, engine.Home, "hJ", 1)
	must(t, err)
	ajSim, err := game.StartBoxTrip(20_000, engine.Away, "aJ", 1)
	must(t, err)
	if sH, _ := game.BoxTrip(20_000, hjSim); !sH.Ended || sH.Served.BaseMs != 0 {
		t.Fatalf("simultaneous mid-Jam sit must release existing immediately at 0s served, got %+v", sH)
	}
	if sA, _ := game.BoxTrip(20_000, ajSim); !sA.Ended || sA.DurationMs != 0 || sA.Served.BaseMs != 0 {
		t.Fatalf("simultaneous mid-Jam sit must release incoming immediately at 0s served, got %+v", sA)
	}

	must(t, game.EndJam(25_000))
	hjDef, err := game.StartBoxTrip(30_000, engine.Home, "hJ", 1)
	must(t, err)
	ajDef, err := game.StartBoxTrip(30_000, engine.Away, "aJ", 1)
	must(t, err)
	if dH, _ := game.BoxTrip(30_000, hjDef); dH.Ended || dH.Served.Running {
		t.Fatalf("between-Jam simultaneous sit must defer until Jam 2, got %+v", dH)
	}
	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.SetJamLineup(jam2, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam2, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(55_000))
	if dH, _ := game.BoxTrip(55_000, hjDef); !dH.Ended || dH.Served.BaseMs != 0 {
		t.Fatalf("Jam 2 start must release both simultaneously seated Jammers, got hJ=%+v", dH)
	}
	if dA, _ := game.BoxTrip(55_000, ajDef); !dA.Ended || dA.DurationMs != 0 || dA.Served.BaseMs != 0 {
		t.Fatalf("Jam 2 start must release both simultaneously seated Jammers, got aJ=%+v", dA)
	}

	// (c) 2nd swap on an already-shortened 1-penalty Jammer.
	g2 := newGame(t, engine.StandardFlatTrackRules())
	must(t, g2.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, g2.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, g2.StartJam(1_000))
	_, err = g2.StartBoxTrip(2_000, engine.Home, "hJ", 1)
	must(t, err)
	ajShort, err := g2.StartBoxTrip(12_000, engine.Away, "aJ", 1) // aJ shortened to 10s
	must(t, err)
	hjSecond, err := g2.StartBoxTrip(16_000, engine.Home, "hJ", 1) // aJ served 4s -> hJ owes 4s
	must(t, err)
	aGot, _ := g2.BoxTrip(16_000, ajShort)
	hGot, _ := g2.BoxTrip(16_000, hjSecond)
	if !aGot.Ended || aGot.Served.BaseMs != 4_000 || hGot.Ended || hGot.ShortenedToMs != 4_000 || hGot.DurationMs != 4_000 {
		t.Fatalf("2nd swap on shortened 1-penalty Jammer failed: aJ=%+v hJ=%+v", aGot, hGot)
	}
}

// Story: WFTDA §2.2.4 en-route/InQueue/between-Jam Star Pass rules, §1.2 roster validation & unrostered merge, and §2.2 lineup guards.
func TestWFTDAG04StarPassEnRouteInQueueAndRosterLineupValidation(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	// Negative SetTeamRoster validation.
	for _, tc := range []struct {
		name   string
		roster []engine.Skater
	}{
		{"empty ID", []engine.Skater{{ID: "", Number: "10"}}},
		{"empty Number", []engine.Skater{{ID: "h-1", Number: ""}}},
		{"duplicate ID", []engine.Skater{{ID: "h-1", Number: "10"}, {ID: "h-1", Number: "20"}}},
		{"captain and alternate", []engine.Skater{{ID: "h-1", Number: "10", Captain: true, Alternate: true}}},
		{"two alternates", []engine.Skater{{ID: "h-1", Number: "10", Alternate: true}, {ID: "h-2", Number: "20", Alternate: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := game.SetTeamRoster(engine.Home, tc.roster); !errors.Is(err, engine.ErrInvalidRoster) {
				t.Fatalf("%s must return ErrInvalidRoster, got %v", tc.name, err)
			}
		})
	}

	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	// SetJamLineup negative checks.
	if err := game.SetJamLineup(jam1, engine.Home, "h-1", "", nil); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("0 blockers must return ErrInvalidLineup, got %v", err)
	}
	if err := game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"unknown"}); !errors.Is(err, engine.ErrUnknownSkater) {
		t.Fatalf("unknown skater must return ErrUnknownSkater, got %v", err)
	}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.StartJam(1_000))

	// En-route Jammer penalty (BoxTripID == 0) blocks Star Pass.
	if _, err := game.RecordPenalty(2_000, engine.Home, "h-1", "B", jam1, false); err != nil {
		t.Fatal(err)
	}
	jTrip, err := game.StartBoxTrip(3_000, engine.Home, "h-1", 1)
	must(t, err)
	must(t, game.EndBoxTrip(4_000, jTrip))

	// En-route Pivot penalty (BoxTripID == 0) and Pivot InQueue both block Star Pass.
	if _, err := game.RecordPenalty(5_000, engine.Home, "h-2", "A", jam1, false); err != nil {
		t.Fatal(err)
	}
	b3, err := game.StartBoxTrip(6_000, engine.Home, "h-3", 1)
	must(t, err)
	b4, err := game.StartBoxTrip(6_500, engine.Home, "h-4", 1)
	must(t, err)
	pTrip, err := game.StartBoxTrip(7_000, engine.Home, "h-2", 1)
	must(t, err)
	if pt, _ := game.BoxTrip(7_000, pTrip); !pt.InQueue {
		t.Fatalf("expected Pivot InQueue, got %+v", pt)
	}
	must(t, game.EndBoxTrip(8_000, pTrip))
	must(t, game.EndBoxTrip(8_000, b3))
	must(t, game.EndBoxTrip(8_000, b4))

	// Open Jammer / Blocker role continuity checks in SetJamLineup between Jams.
	jOpen, err := game.StartBoxTrip(9_000, engine.Home, "h-1", 1)
	must(t, err)
	bOpen, err := game.StartBoxTrip(9_100, engine.Home, "h-5", 1)
	must(t, err)
	must(t, game.EndJam(10_000))

	jam2 := engine.JamID{Period: 1, Number: 2}
	if err := game.SetJamLineup(jam2, engine.Home, "h-2", "h-3", []string{"h-4"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("open Jammer trip must be forced as jammerID, got %v", err)
	}
	if err := game.SetJamLineup(jam2, engine.Home, "h-5", "h-2", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("open Blocker trip must be forbidden as jammerID, got %v", err)
	}
	must(t, game.EndBoxTrip(11_000, jOpen))
	must(t, game.EndBoxTrip(11_000, bOpen))
	// Between-Jam BoxTrip for Jam 2 Pivot (h-6) does not block post-whistle Star Pass for Jam 1.
	must(t, game.SetJamLineup(jam2, engine.Home, "h-1", "h-6", []string{"h-3", "h-4"}))
	_, err = game.StartBoxTrip(12_000, engine.Home, "h-6", 1)
	must(t, err)
	must(t, game.RecordStarPass(jam1, engine.Home, 1))
	// Once Jam 2 starts, h-6 is Jam 2's Pivot in the Box and blocks Jam 2's Star Pass.
	must(t, game.StartJam(40_000))
	must(t, game.RecordStarPass(jam2, engine.Home, 1))

	// Unrostered state recorded before SetTeamRoster must be preserved and merged.
	unrost := newGame(t, engine.StandardFlatTrackRules())
	must(t, unrost.StartJam(1_000))
	must(t, unrost.RemoveSkaterFromPlay(2_000, engine.Home, "h-4", "safety"))
	must(t, unrost.RecordSkaterInjury(3_000, jam1, engine.Home, "h-3", true))
	must(t, unrost.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	roster := unrost.TeamRoster(engine.Home)
	if !roster[3].SafetyRemoved || roster[2].InjurySitOut != 3 || roster[2].PeriodInjuries != 1 {
		t.Fatalf("SetTeamRoster must merge prior unrostered flags, got h-3=%+v h-4=%+v", roster[2], roster[3])
	}
	if err := unrost.SetJamLineup(jam2, engine.Home, "h-1", "h-2", []string{"h-4"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("ineligible SafetyRemoved skater must fail SetJamLineup, got %v", err)
	}
}

// Story: WFTDA §1.2 duplicate jam injury does not double-count, stale jam returns ErrNotCurrentJam, and 2nd-in-period injury bars Period 1 + Overtime after Period 2.
func TestWFTDAG06DuplicateInjuryGuardStaleJamAndOvertimeIneligibility(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 400_000
	game := newGame(t, rules)
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam11 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam11, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
	must(t, game.StartJam(1_000))

	must(t, game.RecordSkaterInjury(2_000, jam11, engine.Home, "h-3", true))
	// Duplicate RecordSkaterInjury in same jam must not increment PeriodInjuries again.
	must(t, game.RecordSkaterInjury(3_000, jam11, engine.Home, "h-3", true))
	if sk := game.TeamRoster(engine.Home)[2]; sk.PeriodInjuries != 1 || sk.RemovedPeriod != 0 || sk.InjurySitOut != 3 {
		t.Fatalf("duplicate jam injury must not double-count, got %+v", sk)
	}

	next := playJams(t, game, 3, 32_000)
	jam15 := engine.JamID{Period: 1, Number: 5}
	must(t, game.SetJamLineup(jam15, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(next))
	if err := game.RecordSkaterInjury(next+1_000, jam11, engine.Home, "h-3", true); !errors.Is(err, engine.ErrNotCurrentJam) {
		t.Fatalf("stale jam must return ErrNotCurrentJam, got %v", err)
	}
	must(t, game.RecordSkaterInjury(next+2_000, jam15, engine.Home, "h-3", true))
	next = playJams(t, game, 3, next+32_000)
	jam19 := engine.JamID{Period: 1, Number: 9}
	if err := game.SetJamLineup(jam19, engine.Home, "h-1", "h-2", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("2nd-injury skater must remain barred for rest of Period 1 even after 3 jams, got %v", err)
	}

	// Expire Period 1 cleanly -> Period 2 resets RemovedPeriod so h-3 is eligible again.
	must(t, game.StartOfficialTimeout(next))
	must(t, game.SetPeriodClock(next+1_000, 1_000))
	must(t, game.EndOfficialTimeout(next+2_000))
	must(t, game.StartJam(next+3_000))
	must(t, game.EndJam(next+10_000))
	jam21 := engine.JamID{Period: 2, Number: 1}
	must(t, game.SetJamLineup(jam21, engine.Home, "h-1", "h-2", []string{"h-3"}))

	// Two injuries in Period 2 bar h-3 for Overtime (which runs in Period 2).
	tP2 := next + 40_000
	must(t, game.StartJam(tP2))
	must(t, game.RecordSkaterInjury(tP2+2_000, jam21, engine.Home, "h-3", true))
	tP2 = playJams(t, game, 3, tP2+32_000)
	jam25 := engine.JamID{Period: 2, Number: 5}
	must(t, game.SetJamLineup(jam25, engine.Home, "h-1", "h-2", []string{"h-3"}))
	must(t, game.StartJam(tP2))
	must(t, game.RecordSkaterInjury(tP2+2_000, jam25, engine.Home, "h-3", true))

	must(t, game.StartOfficialTimeout(tP2+3_000))
	must(t, game.SetPeriodClock(tP2+4_000, 1_000))
	must(t, game.EndOfficialTimeout(tP2+5_000))
	must(t, game.StartJam(tP2+32_000))
	must(t, game.EndJam(tP2+35_000))
	must(t, game.StartOvertime(tP2+40_000))

	otJam := engine.JamID{Period: 2, Number: game.State().Jam + 1}
	if err := game.SetJamLineup(otJam, engine.Home, "h-1", "h-2", []string{"h-3"}); !errors.Is(err, engine.ErrInvalidLineup) {
		t.Fatalf("2nd injury in Period 2 must bar skater in Overtime (Period 2), got %v", err)
	}
}

// Story: WFTDA §4.4.1 AddBoxTripPenalty on a Standing Blocker whose seat was taken preserves <= 2 seated Blockers and lets queued Blockers promote on expiry.
func TestAddBoxTripPenaltyOnStandingBlockerWithTakenSeatQueuesAndPromotes(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-a", "h-b", []string{"h-c", "h-d", "h-e"}))
	must(t, game.StartJam(1_000))

	b1, err := game.StartBoxTrip(2_000, engine.Home, "h-b", 1)
	must(t, err)
	b2, err := game.StartBoxTrip(2_000, engine.Home, "h-c", 1)
	must(t, err)
	must(t, game.SetBoxTripStanding(22_000, b1, true))
	b3, err := game.StartBoxTrip(23_000, engine.Home, "h-d", 1)
	must(t, err)
	b4, err := game.StartBoxTrip(24_000, engine.Home, "h-e", 1)
	must(t, err)

	must(t, game.AddBoxTripPenalty(25_000, b1))
	tripsAt25 := game.BoxTrips(25_000)
	seatedAt25 := 0
	for _, tr := range tripsAt25 {
		if !tr.Ended && tr.Team == engine.Home && tr.Role != engine.RoleJammer && !tr.InQueue && !(tr.Standing && tr.RemainingMs(25_000) <= 10_000) {
			seatedAt25++
		}
	}
	if seatedAt25 != 2 {
		t.Fatalf("expected exactly 2 occupied Blocker seats at 25s, got %d (%+v)", seatedAt25, tripsAt25)
	}

	// At 32s, b2 expires; 2 Blockers (b1 and b3) must occupy both seats with no seat left empty.
	t2, _ := game.BoxTrip(33_000, b2)
	t1, _ := game.BoxTrip(33_000, b1)
	t3, _ := game.BoxTrip(33_000, b3)
	t4, _ := game.BoxTrip(33_000, b4)
	if !t2.Ended || t1.InQueue || !t1.Served.Running || t3.InQueue || !t3.Served.Running || !t4.InQueue {
		t.Fatalf("after b2 expires at 32s, b1 and b3 must fill the 2 seats while b4 waits in queue, got b1=%+v b2=%+v b3=%+v b4=%+v", t1, t2, t3, t4)
	}
}

// Story: WFTDA §4.4.2 RemoveBoxTripPenalty on a 3v2-shortened Jammer drops extraWaivedMs and preserves the first-penalty shortened duration.
func TestRemoveBoxTripPenaltyOnMultiPenaltySwappedJammerPreservesFirstPenalty(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(1_000))

	hT, err := game.StartBoxTrip(2_000, engine.Home, "hJ", 3)
	must(t, err)
	aT, err := game.StartBoxTrip(12_000, engine.Away, "aJ", 2) // hJ served 10s -> aJ shortened to 10_000 ms
	must(t, err)

	must(t, game.RemoveBoxTripPenalty(14_000, aT))
	gotA, _ := game.BoxTrip(14_000, aT)
	if gotA.Penalties != 1 || gotA.DurationMs != 10_000 || gotA.Ended || gotA.RemainingMs(14_000) != 8_000 {
		t.Fatalf("removing 2nd penalty on 3v2-swapped aJ must keep 10s shortened duration, got %+v", gotA)
	}

	// Adding then removing back to 2 and 1 preserves exact unwaived duration.
	must(t, game.AddBoxTripPenalty(15_000, aT))
	if gotA, _ = game.BoxTrip(15_000, aT); gotA.DurationMs != 40_000 || gotA.RemainingMs(15_000) != 37_000 {
		t.Fatalf("adding penalty to shortened 1-pen trip must yield 40s total, got %+v", gotA)
	}
	must(t, game.RemoveBoxTripPenalty(16_000, aT))
	if gotA, _ = game.BoxTrip(16_000, aT); gotA.DurationMs != 10_000 || gotA.Ended || gotA.RemainingMs(16_000) != 6_000 {
		t.Fatalf("removing newly added penalty must return to 10s, got %+v", gotA)
	}

	// Removing a penalty from hJ (3 -> 2) where 1 extra penalty was already waived releases hJ at 10s served.
	must(t, game.RemoveBoxTripPenalty(16_000, hT))
	if gotH, _ := game.BoxTrip(16_000, hT); !gotH.Ended || gotH.DurationMs != 10_000 {
		t.Fatalf("removing 3rd penalty from 3v2-swapped hJ at >=10s served must release immediately, got %+v", gotH)
	}
}

// Story: WFTDA §4.4.3 late RecordPenalty for original skater after SubstituteBoxTrip links BoxTripID cleanly.
func TestLateRecordPenaltyAfterSubstituteBoxTripLinksOriginalSkater(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, game.StartJam(1_000))

	tripID, err := game.StartBoxTrip(2_000, engine.Home, "h-3", 1)
	must(t, err)
	must(t, game.EndJam(10_000))
	must(t, game.SubstituteBoxTrip(11_000, tripID, "h-6"))

	penID, err := game.RecordPenalty(12_000, engine.Home, "h-3", "B", jam1, false)
	must(t, err)

	trip, _ := game.BoxTrip(12_000, tripID)
	if !slices.Equal(trip.PenaltyCodes, []string{"B"}) {
		t.Fatalf("substituted trip must link late original skater code, got %+v", trip)
	}
	var linked bool
	for _, rec := range game.SkaterPenalties(engine.Home) {
		if rec.ID == penID && rec.BoxTripID == tripID {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("penalty %d must link to BoxTripID %d", penID, tripID)
	}
}

// Story: WFTDA §4.4.2 3v2 swap -> AddBoxTripPenalty on shortened Jammer -> 2nd Jammer swap keeps exact served time on shortened first penalty.
func TestMultiPenaltySwappedJammerAddPenaltyThenSecondSwap(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "hJ", "", []string{"hB1"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "aJ", "", []string{"aB1"}))
	must(t, game.StartJam(1_000))

	hT, err := game.StartBoxTrip(2_000, engine.Home, "hJ", 3)
	must(t, err)
	aT, err := game.StartBoxTrip(12_000, engine.Away, "aJ", 2) // hJ served 10s -> aJ shortened to 10_000 ms (extraWaivedMs = 30_000)
	must(t, err)
	must(t, game.EndBoxTrip(13_000, hT))
	must(t, game.AddBoxTripPenalty(14_000, aT)) // aJ now has 3 penalties, DurationMs = 40_000

	// At 16_000, aJ has served 4_000 ms of the shortened 10_000 ms first penalty; hJ sits with 1 penalty.
	hT2, err := game.StartBoxTrip(16_000, engine.Home, "hJ", 1)
	must(t, err)
	gotH2, _ := game.BoxTrip(16_000, hT2)
	gotA, _ := game.BoxTrip(16_000, aT)
	if gotH2.DurationMs != 4_000 || gotH2.ShortenedToMs != 4_000 || gotA.RemainingMs(16_000) != 30_000 {
		t.Fatalf("2nd swap after AddBoxTripPenalty on 3v2-shortened Jammer must owe 4s and leave 30s, got hJ2=%+v aJ=%+v", gotH2, gotA)
	}
}

// Story: WFTDA §4.4.1 Standing Blocker expiring at RemainingMs == 0 promotes queued Blocker who was previously sole active blocker.
func TestStandingBlockerExpiryPromotesQueuedSoleActiveBlocker(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-a", "h-b", []string{"h-c", "h-d"}))
	must(t, game.SetJamLineup(jam1, engine.Away, "a-a", "a-b", []string{"a-c", "a-d"}))
	must(t, game.StartJam(1_000))

	b1, err := game.StartBoxTrip(2_000, engine.Home, "h-b", 1)
	must(t, err)
	_, err = game.StartBoxTrip(5_000, engine.Home, "h-c", 1)
	must(t, err)
	b3, err := game.StartBoxTrip(6_000, engine.Home, "h-d", 1)
	must(t, err)

	// b1 stands at 10s rem; b3 stays InQueue as sole active blocker while b1 & b2 have open trips.
	must(t, game.SetBoxTripStanding(22_000, b1, true))
	if t3, _ := game.BoxTrip(22_000, b3); !t3.InQueue {
		t.Fatalf("sole active blocker must remain InQueue while b1 is still open, got %+v", t3)
	}

	// b1 expires at 32_000 ms and returns to track; b3 must be promoted into the open seat.
	t1, _ := game.BoxTrip(33_000, b1)
	t3, _ := game.BoxTrip(33_000, b3)
	if !t1.Ended || t3.InQueue || !t3.Served.Running {
		t.Fatalf("b1 expiry at 32s must promote queued b3, got b1=%+v b3=%+v", t1, t3)
	}
}

// Story: ClockUndo(EndJam) expiring a Standing-violation Blocker must still promote queued Blockers into the opened seat.
func TestClockUndoEndJamStandingViolationExpiryPromotesQueue(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetJamLineup(jam1, engine.Home, "h-a", "h-b", []string{"h-c", "h-d", "h-e"}))
	must(t, game.StartJam(1_000))

	b1, err := game.StartBoxTrip(2_000, engine.Home, "h-b", 1)
	must(t, err)
	b2, err := game.StartBoxTrip(2_000, engine.Home, "h-c", 3)
	must(t, err)
	// b1 stands legally at 7s remaining (25_000 ms), then EndJam captures running b1.Served.
	must(t, game.SetBoxTripStanding(25_000, b1, true))
	must(t, game.EndJam(26_000))

	// Between jams, adding a penalty pushes b1 >10s (standingViolation=true, occupying seat 2 with b2), so b3 queues.
	must(t, game.AddBoxTripPenalty(27_000, b1))
	b3, err := game.StartBoxTrip(28_000, engine.Home, "h-d", 1)
	must(t, err)
	if t3, _ := game.BoxTrip(28_000, b3); !t3.InQueue {
		t.Fatalf("b3 must queue while standing-violation b1 and b2 occupy 2 seats, got %+v", t3)
	}

	// ClockUndo(EndJam) at 65s rewinds b1 past its 60s expiry at 62s while b2 remains seated, so b1's expiry must promote b3.
	must(t, game.ClockUndo(65_000))
	t1, _ := game.BoxTrip(65_000, b1)
	t2, _ := game.BoxTrip(65_000, b2)
	t3, _ := game.BoxTrip(65_000, b3)
	if !t1.Ended || t2.Ended || t3.InQueue || !t3.Served.Running {
		t.Fatalf("ClockUndo(EndJam) settling standing b1 at expiry must promote queued b3, got b1=%+v b2=%+v b3=%+v", t1, t2, t3)
	}
}

// Story: Stateful randomized invariant test across ClockUndo, box seats, standing cues, penalty edits, and Jammer swaps.
func TestStatefulRandomizedEngineInvariantsWithClockUndo(t *testing.T) {
	homeRoster := standardRoster("h", 8)
	awayRoster := standardRoster("a", 8)
	homeSkaters := rosterIDs(homeRoster)
	awaySkaters := rosterIDs(awayRoster)
	lineupBlockers := [2][]string{
		{"h-2", "h-3", "h-4", "h-5"},
		{"a-2", "a-3", "a-4", "a-5"},
	}
	for seed := range uint64(200) {
		runRandomEngineSeed(t, seed, homeRoster, awayRoster, homeSkaters, awaySkaters, lineupBlockers)
	}
}

func rosterIDs(roster []engine.Skater) []string {
	ids := make([]string, len(roster))
	for i, s := range roster {
		ids[i] = s.ID
	}
	return ids
}

func runRandomEngineSeed(t *testing.T, seed uint64, homeRoster, awayRoster []engine.Skater, homeSkaters, awaySkaters []string, lineupBlockers [2][]string) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed+1, seed*7919+3))
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, homeRoster))
	must(t, game.SetTeamRoster(engine.Away, awayRoster))
	lineupSet := [2]map[engine.JamID]bool{{}, {}}
	var nowMs int64 = 1_000
	for step := range 180 {
		nowMs += int64(rng.IntN(12_000))
		applyRandomEngineStep(rng, game, nowMs, homeSkaters, awaySkaters, lineupSet)
		assertEngineStepInvariants(t, seed, step, nowMs, game, lineupSet, lineupBlockers)
	}
}

func pickRandomTeamSkater(rng *rand.Rand, homeSkaters, awaySkaters []string) (engine.TeamSide, string) {
	if rng.IntN(2) == 1 {
		return engine.Away, awaySkaters[rng.IntN(len(awaySkaters))]
	}
	return engine.Home, homeSkaters[rng.IntN(len(homeSkaters))]
}

func pickRandomBoxTrip(rng *rand.Rand, game *engine.Game, nowMs int64) (engine.BoxTrip, bool) {
	trips := game.BoxTrips(nowMs)
	if len(trips) == 0 {
		return engine.BoxTrip{}, false
	}
	return trips[rng.IntN(len(trips))], true
}

func applyRandomEngineStep(rng *rand.Rand, game *engine.Game, nowMs int64, homeSkaters, awaySkaters []string, lineupSet [2]map[engine.JamID]bool) {
	st := game.State()
	curJam := engine.JamID{Period: st.Period, Number: st.Jam}
	switch rng.IntN(20) {
	case 0, 1:
		_ = game.StartJam(nowMs)
	case 2:
		_ = game.EndJam(nowMs)
	case 3, 4:
		_ = game.ClockUndo(nowMs)
	case 5:
		trySetRandomLineups(game, st, lineupSet)
	case 6, 7:
		team, sk := pickRandomTeamSkater(rng, homeSkaters, awaySkaters)
		_, _ = game.StartBoxTrip(nowMs, team, sk, 1+rng.IntN(3))
	case 8:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			_ = game.AddBoxTripPenalty(nowMs, tr.ID)
		}
	case 9:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			_ = game.RemoveBoxTripPenalty(nowMs, tr.ID)
		}
	case 10:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			_ = game.SetBoxTripStanding(nowMs, tr.ID, rng.IntN(2) == 0)
		}
	case 11:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			_ = game.EndBoxTrip(nowMs, tr.ID)
		}
	case 12:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			skaters := homeSkaters
			if tr.Team == engine.Away {
				skaters = awaySkaters
			}
			_ = game.SubstituteBoxTrip(nowMs, tr.ID, skaters[rng.IntN(len(skaters))])
		}
	case 13:
		if tr, ok := pickRandomBoxTrip(rng, game, nowMs); ok {
			_ = game.SetBoxTripTimingStopped(nowMs, tr.ID, rng.IntN(2) == 0)
		}
	case 14:
		team, sk := pickRandomTeamSkater(rng, homeSkaters, awaySkaters)
		_, _ = game.RecordPenalty(nowMs, team, sk, "B", curJam, false)
	case 15:
		team, sk := pickRandomTeamSkater(rng, homeSkaters, awaySkaters)
		_ = game.RemoveSkaterFromPlay(nowMs, team, sk, "safety")
	case 16:
		if st.Phase == engine.PhaseJam {
			_ = game.AdvanceTrip(curJam, engine.Home, 1)
			_ = game.SetTripScore(curJam, engine.Home, 1, engine.TripScore{BeforeStarPass: rng.IntN(5)})
		}
	case 17:
		_ = game.StartOfficialTimeout(nowMs)
	case 18:
		_ = game.EndOfficialTimeout(nowMs)
	case 19:
		_ = game.EndPeriod(nowMs)
	}
}

func trySetRandomLineups(game *engine.Game, st engine.GameState, lineupSet [2]map[engine.JamID]bool) {
	if st.Phase != engine.PhaseLineup && st.Phase != engine.PhaseBetweenPeriods && st.Phase != engine.PhaseScheduled {
		return
	}
	nextJam := engine.JamID{Period: st.Period, Number: st.Jam + 1}
	if st.Phase == engine.PhaseBetweenPeriods {
		nextJam = engine.JamID{Period: st.Period + 1, Number: 1}
	} else if st.Phase == engine.PhaseScheduled {
		nextJam = engine.JamID{Period: 1, Number: 1}
	}
	if err := game.SetJamLineup(nextJam, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}); err == nil {
		lineupSet[0][nextJam] = true
	}
	if err := game.SetJamLineup(nextJam, engine.Away, "a-1", "a-2", []string{"a-3", "a-4", "a-5"}); err == nil {
		lineupSet[1][nextJam] = true
	}
}

func assertEngineStepInvariants(t *testing.T, seed uint64, step int, nowMs int64, game *engine.Game, lineupSet [2]map[engine.JamID]bool, lineupBlockers [2][]string) {
	t.Helper()
	trips := game.BoxTrips(nowMs)
	seated, openPerSkater := assertBoxSeatsAndOpenTrips(t, seed, step, nowMs, trips)
	assertNoStarvedQueuedBlockers(t, seed, step, nowMs, game, trips, seated, openPerSkater, lineupSet, lineupBlockers)
	assertScoreMatchesJams(t, seed, step, game)
}

func assertBoxSeatsAndOpenTrips(t *testing.T, seed uint64, step int, nowMs int64, trips []engine.BoxTrip) ([2]int, [2]map[string]int) {
	t.Helper()
	var seated [2]int
	openPerSkater := [2]map[string]int{{}, {}}
	for _, tr := range trips {
		if tr.RemainingMs(nowMs) < 0 {
			t.Fatalf("seed=%d step=%d trip %d negative RemainingMs", seed, step, tr.ID)
		}
		if tr.Ended {
			continue
		}
		sk := activeTestTripSkater(tr)
		if sk != "" {
			openPerSkater[tr.Team-engine.Home][sk]++
			if openPerSkater[tr.Team-engine.Home][sk] > 1 {
				t.Fatalf("seed=%d step=%d skater %s has >1 open trip", seed, step, sk)
			}
		}
		if tr.Role != engine.RoleJammer && !tr.InQueue && !(tr.Standing && tr.RemainingMs(nowMs) <= 10_000) {
			seated[tr.Team-engine.Home]++
		}
	}
	for teamIdx, count := range seated {
		if count > 2 {
			t.Fatalf("seed=%d step=%d team %d has %d (>2) occupied Blocker seats: %+v", seed, step, teamIdx+1, count, trips)
		}
	}
	return seated, openPerSkater
}

func activeTestTripSkater(tr engine.BoxTrip) string {
	if tr.SubstitutedBy != "" {
		return tr.SubstitutedBy
	}
	return tr.SkaterID
}

func assertNoStarvedQueuedBlockers(t *testing.T, seed uint64, step int, nowMs int64, game *engine.Game, trips []engine.BoxTrip, seated [2]int, openPerSkater [2]map[string]int, lineupSet [2]map[engine.JamID]bool, lineupBlockers [2][]string) {
	t.Helper()
	stAfter := game.State()
	if stAfter.Phase != engine.PhaseJam || stAfter.JamClock.ComputeDisplayMs(nowMs) <= 0 {
		return
	}
	curJamAfter := engine.JamID{Period: stAfter.Period, Number: stAfter.Jam}
	rosters := [2][]engine.Skater{game.TeamRoster(engine.Home), game.TeamRoster(engine.Away)}
	for _, tr := range trips {
		if tr.Ended || tr.Role == engine.RoleJammer || !tr.InQueue {
			continue
		}
		ti := tr.Team - engine.Home
		if seated[ti] >= 2 {
			continue
		}
		sk := activeTestTripSkater(tr)
		if !tr.RemovedFromPlay && lineupSet[ti][curJamAfter] && isSoleQueuedTestBlocker(sk, curJamAfter.Period, lineupBlockers[ti], openPerSkater[ti], rosters[ti]) {
			continue
		}
		t.Fatalf("seed=%d step=%d team %d seated=%d queued trip %d (%s) starved in queue during active Jam: %+v", seed, step, tr.Team, seated[ti], tr.ID, sk, trips)
	}
}

func isSoleQueuedTestBlocker(sk string, period int, blockers []string, open map[string]int, roster []engine.Skater) bool {
	if !slices.Contains(blockers, sk) {
		return false
	}
	for _, b := range blockers {
		if b == sk || open[b] > 0 {
			continue
		}
		if testSkaterEligible(b, period, roster) {
			return false
		}
	}
	return true
}

func testSkaterEligible(id string, period int, roster []engine.Skater) bool {
	for _, rs := range roster {
		if rs.ID == id {
			return rs.Eligible(period)
		}
	}
	return true
}

func assertScoreMatchesJams(t *testing.T, seed uint64, step int, game *engine.Game) {
	t.Helper()
	var sum [2]int
	for _, jid := range game.JamIDs() {
		for ti, side := range []engine.TeamSide{engine.Home, engine.Away} {
			if js, ok := game.TeamJamScore(jid, side); ok {
				for _, sc := range js.Trips {
					sum[ti] += sc.BeforeStarPass + sc.AfterStarPass
				}
			}
		}
	}
	if score := game.Score(); score.Home != sum[0] || score.Away != sum[1] {
		t.Fatalf("seed=%d step=%d score mismatch: got %+v want %v", seed, step, score, sum)
	}
}

// Story: PT can record an explicit '?' (Unknown) penalty code for Team + Number and resolve it later via EditPenalty.
func TestUnknownPenaltyCodeRecordedAndResolved(t *testing.T) {
	t.Parallel()
	g := newGame(t, engine.StandardFlatTrackRules())
	if err := g.StartJam(1000); err != nil {
		t.Fatalf("StartJam: %v", err)
	}
	jam := g.State().Jam
	jid := engine.JamID{Period: g.State().Period, Number: jam}

	id, err := g.RecordPenalty(2000, engine.Away, "a7", "?", jid, false)
	if err != nil {
		t.Fatalf("RecordPenalty(?): %v", err)
	}
	pens := g.SkaterPenalties(engine.Away)
	if len(pens) != 1 || pens[0].ID != id || pens[0].Code != "?" {
		t.Fatalf("expected 1 unknown penalty, got %+v", pens)
	}

	if err := g.EditPenalty(3000, id, engine.Away, "a7", "B", jid); err != nil {
		t.Fatalf("EditPenalty(? -> B): %v", err)
	}
	pens = g.SkaterPenalties(engine.Away)
	if len(pens) != 1 || pens[0].Code != "B" {
		t.Fatalf("expected resolved penalty code B, got %+v", pens)
	}
}

// Story: EditPenalty and RemovePenalty keep BoxTrip.PenaltyCodes, BoxTripID, CaptainServed RoleBlocker, and FouledOut/RemovedFromPlay in sync.
func TestPenaltyEditAndRemoveSyncBoxAndFoulOut(t *testing.T) {
	verifyEditPenaltyCaptainRoleAndBoxSync(t)
	verifyEditPenaltySkaterJamTeamAndFoulOut(t)
	verifyRemovePenaltySyncsBoxAndFoulOut(t)
}

func verifyEditPenaltyCaptainRoleAndBoxSync(t *testing.T) {
	t.Helper()
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, g.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
	must(t, g.StartJam(1_000))

	// Captain h-1 is Jammer in Jam 1, serves CaptainServed '?' penalty on a RoleBlocker box trip.
	capPen, err := g.RecordPenalty(2_000, engine.Home, "h-1", "?", jam1, true)
	must(t, err)
	capTrip, err := g.StartBoxTrip(3_000, engine.Home, "h-1", 1)
	must(t, err)
	must(t, g.EditPenalty(4_000, capPen, engine.Home, "h-1", "N", jam1))

	trip, _ := g.BoxTrip(4_000, capTrip)
	if !slices.Equal(trip.PenaltyCodes, []string{"N"}) {
		t.Fatalf("EditPenalty must update BoxTrip.PenaltyCodes in place, got %+v", trip.PenaltyCodes)
	}
	pens := g.SkaterPenalties(engine.Home)
	if len(pens) != 1 || !pens[0].CaptainServed || pens[0].Role != engine.RoleBlocker || pens[0].BoxTripID != capTrip {
		t.Fatalf("CaptainServed EditPenalty must preserve RoleBlocker and BoxTripID, got %+v", pens[0])
	}
}

func verifyEditPenaltySkaterJamTeamAndFoulOut(t *testing.T) {
	t.Helper()
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	must(t, g.SetTeamRoster(engine.Away, standardRoster("a", 6)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, g.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, g.StartJam(1_000))

	// Fill 2 box seats so h-2's open trip queues with StandingBesideBox once fouled out.
	_, err := g.StartBoxTrip(1_500, engine.Home, "h-4", 1)
	must(t, err)
	_, err = g.StartBoxTrip(1_600, engine.Home, "h-5", 1)
	must(t, err)
	pMove, err := g.RecordPenalty(2_000, engine.Home, "h-2", "C", jam1, false)
	must(t, err)
	for i := range 6 {
		_, err := g.RecordPenalty(2_010+int64(i)*10, engine.Home, "h-2", "B", jam1, false)
		must(t, err)
	}
	h2TripID, err := g.StartBoxTrip(2_200, engine.Home, "h-2", 2)
	must(t, err)
	if h2Trip, _ := g.BoxTrip(2_200, h2TripID); !h2Trip.RemovedFromPlay || !h2Trip.StandingBesideBox {
		t.Fatalf("expected fouled-out queued h-2 to stand beside box, got %+v", h2Trip)
	}
	for i := range 6 {
		_, err := g.RecordPenalty(2_300+int64(i)*10, engine.Home, "h-3", "A", jam1, false)
		must(t, err)
	}
	h3TripID, err := g.StartBoxTrip(2_400, engine.Home, "h-3", 7)
	must(t, err)

	// Reassign pMove from h-2 (7->6) to h-3 (6->7): clears h-2 foul-out/RemovedFromPlay, fouls out h-3, relinks BoxTrip.
	must(t, g.EditPenalty(3_000, pMove, engine.Home, "h-3", "D", jam1))
	roster := g.TeamRoster(engine.Home)
	if roster[1].FouledOut || !roster[2].FouledOut {
		t.Fatalf("EditPenalty must clear old skater FouledOut and set new skater FouledOut, h-2=%v h-3=%v", roster[1].FouledOut, roster[2].FouledOut)
	}
	h2Trip, _ := g.BoxTrip(3_000, h2TripID)
	h3Trip, _ := g.BoxTrip(3_000, h3TripID)
	if h2Trip.RemovedFromPlay || h2Trip.StandingBesideBox || !slices.Equal(h2Trip.PenaltyCodes, []string{"B"}) {
		t.Fatalf("old skater trip must clear foul-out flags and remove moved code, got %+v", h2Trip)
	}
	if !h3Trip.RemovedFromPlay || len(h3Trip.PenaltyCodes) != 7 || h3Trip.PenaltyCodes[6] != "D" {
		t.Fatalf("new skater trip must gain RemovedFromPlay and code D, got %+v", h3Trip)
	}

	// Reassign across teams (Home -> Away) and jams (jam1 -> jam2 ended trip).
	must(t, g.EndJam(4_000))
	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, g.SetJamLineup(jam2, engine.Away, "a-1", "a-2", []string{"a-3"}))
	must(t, g.StartJam(35_000))
	awayTripID, err := g.StartBoxTrip(36_000, engine.Away, "a-3", 1)
	must(t, err)
	must(t, g.EndBoxTrip(37_000, awayTripID))
	must(t, g.EditPenalty(38_000, pMove, engine.Away, "a-3", "E", jam2))

	if h3After, _ := g.BoxTrip(38_000, h3TripID); len(h3After.PenaltyCodes) != 6 {
		t.Fatalf("cross-team EditPenalty must remove code from old trip, got %+v", h3After)
	}
	if g.TeamRoster(engine.Home)[2].FouledOut {
		t.Fatal("cross-team EditPenalty dropping h-3 to 6 penalties must clear FouledOut")
	}
	if awayTrip, _ := g.BoxTrip(38_000, awayTripID); !slices.Equal(awayTrip.PenaltyCodes, []string{"E"}) {
		t.Fatalf("cross-team/jam EditPenalty must link to ended trip in jam2, got %+v", awayTrip)
	}
	awayPens := g.SkaterPenalties(engine.Away)
	if len(awayPens) != 1 || awayPens[0].BoxTripID != awayTripID || awayPens[0].Jam != jam2 {
		t.Fatalf("unexpected Away penalty record after edit: %+v", awayPens)
	}
}

func verifyRemovePenaltySyncsBoxAndFoulOut(t *testing.T) {
	t.Helper()
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetTeamRoster(engine.Home, standardRoster("h", 7)))
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, g.SetJamLineup(jam1, engine.Home, "h-1", "h-2", []string{"h-3", "h-4", "h-5"}))
	must(t, g.StartJam(1_000))

	_, err := g.StartBoxTrip(1_500, engine.Home, "h-2", 1)
	must(t, err)
	_, err = g.StartBoxTrip(1_600, engine.Home, "h-3", 1)
	must(t, err)
	tripH4, err := g.StartBoxTrip(1_700, engine.Home, "h-4", 2)
	must(t, err)

	// Two duplicate 'B' penalties link to tripH4, plus 5 more to foul out h-4.
	var pB1, pLast engine.PenaltyID
	for i := range 7 {
		code := "C"
		if i < 2 {
			code = "B"
		}
		id, err := g.RecordPenalty(2_000+int64(i)*10, engine.Home, "h-4", code, jam1, false)
		must(t, err)
		if i == 0 {
			pB1 = id
		}
		pLast = id
	}
	if !g.TeamRoster(engine.Home)[3].FouledOut {
		t.Fatal("expected h-4 FouledOut at 7 penalties")
	}

	// Removing one 'B' must remove only ONE 'B' from PenaltyCodes and clear FouledOut + RemovedFromPlay + StandingBesideBox.
	must(t, g.RemovePenalty(3_000, pB1))
	if g.TeamRoster(engine.Home)[3].FouledOut {
		t.Fatal("RemovePenalty dropping skater to 6 penalties must clear FouledOut")
	}
	tr, _ := g.BoxTrip(3_000, tripH4)
	if !slices.Equal(tr.PenaltyCodes, []string{"B"}) || tr.RemovedFromPlay || tr.StandingBesideBox {
		t.Fatalf("RemovePenalty must trim single code and clear foul-out trip flags, got %+v", tr)
	}

	// If skater ALSO has SafetyRemoved, re-fouling out and removing a penalty must clear FouledOut while preserving RemovedFromPlay.
	must(t, g.RemoveSkaterFromPlay(3_500, engine.Home, "h-4", "safety"))
	_, err = g.RecordPenalty(3_600, engine.Home, "h-4", "D", jam1, false)
	must(t, err)
	must(t, g.RemovePenalty(3_700, pLast))
	sk := g.TeamRoster(engine.Home)[3]
	tr, _ = g.BoxTrip(3_700, tripH4)
	if sk.FouledOut || !sk.SafetyRemoved || !tr.RemovedFromPlay {
		t.Fatalf("SafetyRemoved must keep RemovedFromPlay=true after FouledOut clears, sk=%+v tr=%+v", sk, tr)
	}
}

// Story: when PLT is unstaffed (no lineup recorded), PBT can seat both jammers with an explicit Jammer role override
// and trigger a standard opposing-jammer box exchange.
func TestPBTCanSeatJammersIndependentlyWithoutLineup(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, []engine.Skater{{ID: "h1", Number: "1"}}))
	must(t, game.SetTeamRoster(engine.Away, []engine.Skater{{ID: "a1", Number: "2"}}))
	must(t, game.StartJam(1_000))
	idHome, err := game.StartBoxTripWithRole(5_000, engine.Home, "h1", 1, engine.RoleJammer)
	must(t, err)
	idAway, err := game.StartBoxTripWithRole(15_000, engine.Away, "a1", 1, engine.RoleJammer)
	must(t, err)
	var homeTrip, awayTrip engine.BoxTrip
	for _, bt := range game.BoxTrips(15_000) {
		switch bt.ID {
		case idHome:
			homeTrip = bt
		case idAway:
			awayTrip = bt
		}
	}
	if homeTrip.Role != engine.RoleJammer || awayTrip.Role != engine.RoleJammer {
		t.Fatalf("expected both trips to record RoleJammer, got home=%q away=%q", homeTrip.Role, awayTrip.Role)
	}
	if !homeTrip.Ended {
		t.Fatalf("first jammer should be immediately releasable on opposing jammer arrival, got %+v", homeTrip)
	}
	if rem := awayTrip.RemainingMs(15_000); rem != 10_000 {
		t.Fatalf("second jammer should owe the 10s served by the first jammer, got %dms", rem)
	}
}
