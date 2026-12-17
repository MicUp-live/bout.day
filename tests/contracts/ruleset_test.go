package contracts

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"jamline/internal/engine"
	"jamline/internal/service"
)

// Story: the Create bout form lists every preset with the exact rules it will start from.
func TestRulesetPresetsAreListedForTheBoutForm(t *testing.T) {
	b := newBackend(t)
	var presets []engine.RulesetPreset
	b.browser(t).into(b.browser(t).get("/api/rulesets"), &presets)
	byID := presetsByID(t, presets)
	if len(presets) == 0 || presets[0].ID != engine.StandardFlatTrackPresetID || byID["standard-flat-track"] != engine.StandardFlatTrackRules() {
		t.Fatalf("standard flat track must come first and match the root ruleset, got %+v", presets)
	}
	if jr := byID["jrda-flat-track"]; !jr.SuddenScoring || !jr.InjuryContinuation || jr.PeriodDurationMs != 30*60_000 {
		t.Fatalf("JRDA turns on sudden scoring and injury continuation, got %+v", jr)
	}
	if s := byID["sevens"]; s.Periods != 1 || s.PeriodDurationMs != 21*60_000 || s.TeamTimeouts != 0 || s.OfficialReviewsPerPeriod != 0 || s.FoulOutLimit != 4 || s.MaxRosterSize != 7 {
		t.Fatalf("sevens is one 21-minute period, no timeouts or reviews, foul out at 4, got %+v", s)
	}
	if s := byID["short-2x20"]; s.Periods != 2 || s.PeriodDurationMs != 20*60_000 || s.JamDurationMs != 2*60_000 || s.TeamTimeouts != 2 || s.OfficialReviewsPerPeriod != 1 {
		t.Fatalf("short format, got %+v", s)
	}
	if s := byID["single-period-30"]; s.Periods != 1 || s.PeriodDurationMs != 30*60_000 || s.TeamTimeouts != 2 || s.OfficialReviewsPerPeriod != 1 {
		t.Fatalf("single period, got %+v", s)
	}
	assertSnakeCaseRuleset(t, b.browser(t).get("/api/rulesets").raw)
}

func presetsByID(t *testing.T, presets []engine.RulesetPreset) map[string]engine.Ruleset {
	t.Helper()
	byID := map[string]engine.Ruleset{}
	for _, p := range presets {
		if p.Name == "" || p.Summary == "" {
			t.Fatalf("preset %q needs a name and summary: %+v", p.ID, p)
		}
		if _, err := engine.NewGame(p.Ruleset); err != nil {
			t.Fatalf("preset %q is not a valid ruleset: %v", p.ID, err)
		}
		byID[p.ID] = p.Ruleset
	}
	return byID
}

func assertSnakeCaseRuleset(t *testing.T, raw []byte) {
	t.Helper()
	var wire []map[string]any
	must(t, json.Unmarshal(raw, &wire))
	r, _ := wire[0]["ruleset"].(map[string]any)
	for key, want := range map[string]float64{"foul_out_limit": 7, "injury_sit_out_jams": 3, "penalty_standing_cue_ms": 10_000} {
		if r[key] != want {
			t.Fatalf("rulesets are served with snake_case fields, got %v", r)
		}
	}
}

// Story: a Head NSO picks the Sevens preset and tweaks one rule; the bout, its snapshots and timeout allowances follow.
func TestBoutCreatedFromPresetWithOverrides(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_id": "sevens", "ruleset_overrides": map[string]any{"foul_out_limit": 5}}), &bout)
	if bout.RulesetID != "sevens" || bout.Ruleset == nil || bout.Ruleset.FoulOutLimit != 5 || bout.Ruleset.PeriodDurationMs != 21*60_000 {
		t.Fatalf("bout view should carry the resolved ruleset, got %+v", bout)
	}
	var snap service.PublicSnapshot
	o.into(o.get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if snap.State.Ruleset.FoulOutLimit != 5 || snap.State.Ruleset.Periods != 1 || snap.State.PeriodClock.BaseMs != 21*60_000 {
		t.Fatalf("public snapshot should carry the ruleset, got %+v", snap.State.Ruleset)
	}
	if snap.State.Teams.Home.TimeoutsLeft != 0 || snap.State.Teams.Home.ReviewsLeft != 0 {
		t.Fatalf("sevens has no timeouts or reviews, got %+v", snap.State.Teams.Home)
	}
	for _, bad := range []map[string]any{{"penalty_standing_cue_ms": 31_000}, {"injury_sit_out_jams": -1}, {"intermission_duration_ms": -1}, {"no_such_rule": 1}} {
		if r := o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "ruleset_overrides": bad}); r.status != http.StatusBadRequest {
			t.Fatalf("override %v must be refused, got %d", bad, r.status)
		}
	}
	var custom service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "ruleset_id": "league-scrimmage"}), &custom)
	if custom.RulesetID != "league-scrimmage" || custom.Ruleset == nil || *custom.Ruleset != engine.StandardFlatTrackRules() {
		t.Fatalf("a custom ruleset id starts from standard flat track, got %+v", custom)
	}
}

// Story: the ruleset can change while the bout is scheduled, re-seeding clocks and allowances, and is locked once play starts.
func TestBoutRulesetChangesOnlyBeforeTheFirstJam(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	update := map[string]any{"title": "Contract Bout", "sanctioning_body": "Test Body", "ruleset_id": "short-2x20",
		"ruleset_overrides": map[string]any{"team_timeouts": 1}}
	var updated service.BoutView
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, update), &updated)
	if updated.RulesetID != "short-2x20" || updated.Ruleset == nil || updated.Ruleset.TeamTimeouts != 1 || updated.Ruleset.PeriodDurationMs != 20*60_000 {
		t.Fatalf("pre-bout update should apply the preset and overrides, got %+v", updated)
	}
	var snap service.PublicSnapshot
	o.into(o.get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if snap.State.PeriodClock.BaseMs != 20*60_000 || snap.State.Teams.Home.TimeoutsLeft != 1 || len(snap.Teams.Home.Roster) != 5 {
		t.Fatalf("snapshot should restart from the new rules and keep rosters, got clock %+v team %+v", snap.State.PeriodClock, snap.State.Teams.Home)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM bout_teams WHERE bout_id = $1 AND timeouts_left = 1`, bout.ID); n != 2 {
		t.Fatalf("bout_teams should hold the new timeout allowance, got %d rows", n)
	}
	if r := o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"ruleset_overrides": map[string]any{"periods": 0}}); r.status != http.StatusBadRequest {
		t.Fatalf("an invalid ruleset update must be refused, got %d", r.status)
	}

	token := o.hnsoToken(t, bout)
	b.command(t, token, bout.ID, service.Command{Type: "start_jam"})
	r := o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"title": "Late", "ruleset_id": "standard-flat-track"})
	if r.status != http.StatusConflict {
		t.Fatalf("a started bout's ruleset is locked, got %d %s", r.status, r.raw)
	}
	var after service.BoutView
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"title": "Renamed"}), &after)
	if after.Title != "Renamed" || after.RulesetID != "short-2x20" {
		t.Fatalf("details still update without touching the ruleset, got %+v", after)
	}
}

// Story: rulesets stored before the snake_case fields existed keep loading, and legacy override keys still apply.
func TestLegacyRulesetJSONStillLoads(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	must(t, json.Unmarshal([]byte(`{"Periods":1,"PeriodDurationMs":900000,"FoulOutLimit":5}`), &rules))
	if rules.Periods != 1 || rules.PeriodDurationMs != 900_000 || rules.FoulOutLimit != 5 || rules.InjurySitOutJams != 3 {
		t.Fatalf("legacy keys overlay the defaults, got %+v", rules)
	}
	if err := json.Unmarshal([]byte(`{"LeagueID":"x"}`), &rules); err == nil {
		t.Fatal("unknown ruleset fields must be refused")
	}
}

func TestInjurySitOutAndRemovalFollowTheRuleset(t *testing.T) {
	jam := engine.JamID{Period: 1, Number: 1}
	injure := func(rules engine.Ruleset) engine.Skater {
		t.Helper()
		game := newGame(t, rules)
		must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
		must(t, game.SetJamLineup(jam, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
		must(t, game.StartJam(1_000))
		must(t, game.RecordSkaterInjury(5_000, jam, engine.Home, "h-3", true))
		return game.TeamRoster(engine.Home)[2]
	}
	rules := engine.StandardFlatTrackRules()
	rules.InjurySitOutJams = 1
	if sk := injure(rules); sk.InjurySitOut != 1 {
		t.Fatalf("sit-out should last the configured jams, got %+v", sk)
	}
	rules.InjurySitOutJams = 0
	if sk := injure(rules); sk.InjurySitOut != 0 || !sk.Eligible(1) {
		t.Fatalf("zero sit-out jams records the injury without a sit-out, got %+v", sk)
	}

	removal := func(maxInjuries int) engine.Skater {
		t.Helper()
		rules := engine.StandardFlatTrackRules()
		rules.MaxInjuriesPerPeriod = maxInjuries
		game := newGame(t, rules)
		must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 7)))
		next := int64(1_000)
		for n := 1; n <= 2; n++ {
			jam := engine.JamID{Period: 1, Number: n}
			must(t, game.SetJamLineup(jam, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
			must(t, game.StartJam(next))
			must(t, game.RecordSkaterInjury(next+1_000, jam, engine.Home, "h-3", true))
			must(t, game.EndJam(next+1_000))
			next += 40_000
		}
		return game.TeamRoster(engine.Home)[2]
	}
	if sk := removal(2); sk.RemovedPeriod != 1 {
		t.Fatalf("a second injury in the period removes the skater by default, got %+v", sk)
	}
	if sk := removal(0); sk.RemovedPeriod != 0 || sk.PeriodInjuries != 2 {
		t.Fatalf("zero max injuries never removes the skater, got %+v", sk)
	}
	if sk := removal(3); sk.RemovedPeriod != 0 {
		t.Fatalf("a higher limit tolerates a second injury, got %+v", sk)
	}
}

func TestPenaltyStandingCueFollowsTheRuleset(t *testing.T) {
	standAt := func(cueMs int64) engine.BoxTrip {
		t.Helper()
		rules := engine.StandardFlatTrackRules()
		rules.PenaltyStandingCueMs = cueMs
		game := newGame(t, rules)
		must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 6)))
		jam := engine.JamID{Period: 1, Number: 1}
		must(t, game.SetJamLineup(jam, engine.Home, "h-1", "h-2", []string{"h-3", "h-4"}))
		must(t, game.StartJam(1_000))
		trip, err := game.StartBoxTrip(2_000, engine.Home, "h-2", 1)
		must(t, err)
		must(t, game.SetBoxTripStanding(17_000, trip, true))
		got, _ := game.BoxTrip(18_000, trip)
		return got
	}
	if trip := standAt(10_000); !trip.TimingStopped {
		t.Fatalf("standing with 15s left is early under the 10s cue, got %+v", trip)
	}
	if trip := standAt(20_000); trip.TimingStopped || !trip.Served.Running {
		t.Fatalf("standing with 15s left is on time under a 20s cue, got %+v", trip)
	}
}

func TestIntermissionClockCountsDownBetweenPeriods(t *testing.T) {
	rules := shortPeriodRules()
	rules.IntermissionDurationMs = 600_000
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	st := game.State()
	if st.Phase != engine.PhaseBetweenPeriods || !st.IntermissionClock.Running || st.IntermissionClock.ComputeDisplayMs(130_000) != 540_000 {
		t.Fatalf("intermission should count down from the period end, got %+v", st)
	}
	must(t, game.StartJam(200_000))
	if st := game.State(); st.Period != 2 || st.IntermissionClock.Running {
		t.Fatalf("the next period's first jam clears the intermission clock, got %+v", st)
	}
	must(t, game.EndJam(270_000))
	if st := game.State(); st.Phase != engine.PhaseRegulationEnded || st.IntermissionClock.Running {
		t.Fatalf("no intermission after the last period, got %+v", st)
	}

	rules.IntermissionDurationMs = 0
	untimed := newGame(t, rules)
	must(t, untimed.StartJam(1_000))
	must(t, untimed.EndJam(70_000))
	if st := untimed.State(); st.IntermissionClock.Running {
		t.Fatalf("a zero intermission stays untimed, got %+v", st)
	}
}

func TestReplaceRulesOnlyBeforeTheFirstJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.SetTeamRoster(engine.Home, standardRoster("h", 6)))
	sevens, _ := engine.PresetByID("sevens")
	must(t, game.ReplaceRules(sevens.Ruleset))
	if st := game.State(); st.PeriodClock.BaseMs != 21*60_000 || st.Teams[0].TimeoutsLeft != 0 || len(game.TeamRoster(engine.Home)) != 6 {
		t.Fatalf("replacing rules re-seeds clocks and allowances and keeps rosters, got %+v", st)
	}
	must(t, game.StartJam(1_000))
	if err := game.ReplaceRules(engine.StandardFlatTrackRules()); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("rules are locked once a jam starts, got %v", err)
	}
}

// Story: a typo or crafted payload cannot make the scorekeeper grid render thousands of buttons or the scoreboard
// thousands of pips; every numeric rule has a ceiling that names the key, and no preset comes near it.
func TestRulesetNumbersHaveSensibleCeilings(t *testing.T) {
	over := map[string]func(*engine.Ruleset){
		"periods":                              func(r *engine.Ruleset) { r.Periods = 10 },
		"period_duration_ms":                   func(r *engine.Ruleset) { r.PeriodDurationMs = 3*60*60_000 + 1 },
		"jam_duration_ms":                      func(r *engine.Ruleset) { r.JamDurationMs = 60*60_000 + 1 },
		"lineup_duration_ms":                   func(r *engine.Ruleset) { r.LineupDurationMs = 60*60_000 + 1 },
		"overtime_lineup_duration_ms":          func(r *engine.Ruleset) { r.OvertimeLineupDurationMs = 60*60_000 + 1 },
		"post_timeout_start_limit_ms":          func(r *engine.Ruleset) { r.PostTimeoutStartLimitMs = 60*60_000 + 1 },
		"short_period_threshold_ms":            func(r *engine.Ruleset) { r.ShortPeriodThresholdMs = 60*60_000 + 1 },
		"penalty_duration_ms":                  func(r *engine.Ruleset) { r.PenaltyDurationMs = 60*60_000 + 1 },
		"team_timeout_duration_ms":             func(r *engine.Ruleset) { r.TeamTimeoutDurationMs = 60*60_000 + 1 },
		"sudden_scoring_jam_duration_ms":       func(r *engine.Ruleset) { r.SuddenScoringJamDurationMs = 60*60_000 + 1 },
		"team_timeouts":                        func(r *engine.Ruleset) { r.TeamTimeouts = 21 },
		"official_reviews_per_period":          func(r *engine.Ruleset) { r.OfficialReviewsPerPeriod = 21 },
		"sudden_scoring_min_points_difference": func(r *engine.Ruleset) { r.SuddenScoringMinPointsDifference = 1001 },
		"sudden_scoring_max_trailing_points":   func(r *engine.Ruleset) { r.SuddenScoringMaxTrailingPoints = 1001 },
		"foul_out_limit":                       func(r *engine.Ruleset) { r.FoulOutLimit = 21 },
		"max_roster_size":                      func(r *engine.Ruleset) { r.MaxRosterSize = 51 },
		"min_eligible_skaters":                 func(r *engine.Ruleset) { r.MinEligibleSkaters = 51 },
		"max_points_per_trip":                  func(r *engine.Ruleset) { r.MaxPointsPerTrip = 21 },
		"late_score_correction_threshold_ms":   func(r *engine.Ruleset) { r.LateScoreCorrectionThresholdMs = 3*60*60_000 + 1 },
		"penalty_standing_cue_ms":              func(r *engine.Ruleset) { r.PenaltyStandingCueMs = r.PenaltyDurationMs + 1 },
		"injury_sit_out_jams":                  func(r *engine.Ruleset) { r.InjurySitOutJams = 21 },
		"max_injuries_per_period":              func(r *engine.Ruleset) { r.MaxInjuriesPerPeriod = 21 },
		"intermission_duration_ms":             func(r *engine.Ruleset) { r.IntermissionDurationMs = 3*60*60_000 + 1 },
	}
	for key, mutate := range over {
		t.Run(key, func(t *testing.T) {
			r := engine.StandardFlatTrackRules()
			mutate(&r)
			err := r.Validate()
			var field *engine.RulesetFieldError
			if !errors.As(err, &field) || field.Key != key || !strings.HasPrefix(err.Error(), key+" must be between") {
				t.Fatalf("%s over its ceiling should name the key, got %v", key, err)
			}
		})
	}
	for _, p := range engine.RulesetPresets() {
		if err := p.Ruleset.Validate(); err != nil {
			t.Fatalf("preset %s must stay inside the ceilings: %v", p.ID, err)
		}
	}
	b := newBackend(t)
	o := b.newOwner(t)
	res := o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"max_points_per_trip": 100000}})
	if res.status != http.StatusBadRequest {
		t.Fatalf("an absurd trip cap should be a 400, got %d", res.status)
	}
}

// Story: a Head NSO swaps a scheduled bout to Sevens while scoreboards are open; they get the new clocks and
// allowances over the public channel without reloading.
func TestChangingARulesetBroadcastsTheNewState(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	before := len(b.pub.on(service.PublicChannel(bout.ID)))
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"title": "Retitled"}), &service.BoutView{})
	if got := len(b.pub.on(service.PublicChannel(bout.ID))); got != before {
		t.Fatalf("a title-only update changes no clocks and must not publish, got %d new deltas", got-before)
	}
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"ruleset_id": "sevens"}), &service.BoutView{})
	sent := b.pub.on(service.PublicChannel(bout.ID))
	if len(sent) != before+1 {
		t.Fatalf("a ruleset change publishes one snapshot, got %d new deltas", len(sent)-before)
	}
	delta, ok := sent[len(sent)-1].(service.StateDelta)
	if !ok || delta.BoutID != bout.ID || delta.State.Ruleset.Periods != 1 || delta.State.Ruleset.MaxRosterSize != 7 ||
		delta.State.PeriodClock.BaseMs != 21*60_000 || delta.State.Teams.Home.TimeoutsLeft != 0 {
		t.Fatalf("the delta should carry the Sevens ruleset and re-seeded clocks, got %#v", sent[len(sent)-1])
	}
	var snap service.PublicSnapshot
	o.into(o.get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if delta.State.Ruleset != snap.State.Ruleset {
		t.Fatalf("ruleset changes must publish the full rules from hydration: %+v", delta.State.Ruleset)
	}
	if delta.LastEventTs != snap.LastEventTs {
		t.Fatalf("the delta must not look older than the snapshot clients already hold: %d vs %d", delta.LastEventTs, snap.LastEventTs)
	}
	raw, err := json.Marshal(delta)
	must(t, err)
	var wire map[string]any
	must(t, json.Unmarshal(raw, &wire))
	if _, typed := wire["type"]; typed {
		t.Fatalf("a state refresh is not a command event and must carry no type: %s", raw)
	}
	if r := o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"ruleset_overrides": map[string]any{"periods": 0}}); r.status != http.StatusBadRequest {
		t.Fatalf("a refused change must be a 400, got %d", r.status)
	}
	if got := len(b.pub.on(service.PublicChannel(bout.ID))); got != before+1 {
		t.Fatalf("a refused ruleset change must not publish, got %d deltas", got-before)
	}
}

// Story: a bad rule tells the Head NSO which one, instead of a generic "invalid request".
func TestInvalidRulesetRejectionNamesTheField(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	for _, tc := range []struct {
		overrides map[string]any
		want      string
	}{
		{map[string]any{"penalty_standing_cue_ms": 45_000}, "penalty_standing_cue_ms must be between 0 and 30000"},
		{map[string]any{"max_points_per_trip": 5000}, "max_points_per_trip must be between 0 and 20"},
		{map[string]any{"periods": 0}, "periods must be between 1 and 9"},
		{map[string]any{"jam_lenght_ms": 1}, "jam_lenght_ms"},
	} {
		for _, r := range []response{
			o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "ruleset_overrides": tc.overrides}),
			o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"ruleset_overrides": tc.overrides}),
		} {
			var body struct{ Error, Message string }
			must(t, json.Unmarshal(r.raw, &body))
			if r.status != http.StatusBadRequest || body.Error != "INVALID_REQUEST" || !strings.Contains(body.Message, tc.want) {
				t.Fatalf("override %v should 400 with %q, got %d %s", tc.overrides, tc.want, r.status, r.raw)
			}
		}
	}
}
