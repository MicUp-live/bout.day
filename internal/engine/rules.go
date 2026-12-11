package engine

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
)

type Ruleset struct {
	Periods                  int   `json:"periods"`
	PeriodDurationMs         int64 `json:"period_duration_ms"`
	JamDurationMs            int64 `json:"jam_duration_ms"`
	LineupDurationMs         int64 `json:"lineup_duration_ms"`
	OvertimeLineupDurationMs int64 `json:"overtime_lineup_duration_ms"`
	PostTimeoutStartLimitMs  int64 `json:"post_timeout_start_limit_ms"`
	ShortPeriodThresholdMs   int64 `json:"short_period_threshold_ms"`
	ResetJamNumberEachPeriod bool  `json:"reset_jam_number_each_period"`
	// IntermissionDurationMs is the countdown shown between periods; zero leaves the intermission untimed.
	IntermissionDurationMs           int64 `json:"intermission_duration_ms"`
	MaxPointsPerTrip                 int   `json:"max_points_per_trip"`
	LateScoreCorrectionThresholdMs   int64 `json:"late_score_correction_threshold_ms"`
	SuddenScoring                    bool  `json:"sudden_scoring"`
	SuddenScoringMinPointsDifference int   `json:"sudden_scoring_min_points_difference"`
	SuddenScoringMaxTrailingPoints   int   `json:"sudden_scoring_max_trailing_points"`
	SuddenScoringJamDurationMs       int64 `json:"sudden_scoring_jam_duration_ms"`
	InjuryContinuation               bool  `json:"injury_continuation"`
	PenaltyDurationMs                int64 `json:"penalty_duration_ms"`
	// PenaltyStandingCueMs is the remaining box time at which a seated skater is cued to stand.
	PenaltyStandingCueMs     int64 `json:"penalty_standing_cue_ms"`
	TeamTimeouts             int   `json:"team_timeouts"`
	OfficialReviewsPerPeriod int   `json:"official_reviews_per_period"`
	TeamTimeoutDurationMs    int64 `json:"team_timeout_duration_ms"`
	FoulOutLimit             int   `json:"foul_out_limit"`
	// InjurySitOutJams is how many jams an injured skater sits out; zero records the injury without a sit-out.
	InjurySitOutJams int `json:"injury_sit_out_jams"`
	// MaxInjuriesPerPeriod removes a skater for the period on that many injuries; zero never removes.
	MaxInjuriesPerPeriod int `json:"max_injuries_per_period"`
	MaxRosterSize        int `json:"max_roster_size"`
	MinEligibleSkaters   int `json:"min_eligible_skaters"`
}

// legacyRulesetKeys maps the Go field names that rulesets were stored and overridden with before the JSON tags existed.
var legacyRulesetKeys = func() map[string]string {
	t := reflect.TypeFor[Ruleset]()
	keys := make(map[string]string, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		keys[f.Name], _, _ = strings.Cut(f.Tag.Get("json"), ",")
	}
	return keys
}()

// UnmarshalJSON overlays the given fields onto r, accepting legacy Go field names and refusing unknown fields.
func (r *Ruleset) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	normalized := make(map[string]json.RawMessage, len(raw))
	for k, v := range raw {
		if tag, ok := legacyRulesetKeys[k]; ok {
			k = tag
		}
		normalized[k] = v
	}
	canonical, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	type plain Ruleset
	dec := json.NewDecoder(bytes.NewReader(canonical))
	dec.DisallowUnknownFields()
	return dec.Decode((*plain)(r))
}

// Defaults for the override fields mirror CRG ScoreBoard rules/Rule.java, except TeamTimeoutDurationMs: CRG has no team timeout duration, so it is WFTDA 1.3.1.
func StandardFlatTrackRules() Ruleset {
	return Ruleset{
		Periods:                          2,
		PeriodDurationMs:                 30 * 60_000,
		JamDurationMs:                    2 * 60_000,
		LineupDurationMs:                 30_000,
		OvertimeLineupDurationMs:         60_000,
		PostTimeoutStartLimitMs:          30_000,
		ShortPeriodThresholdMs:           30_000,
		ResetJamNumberEachPeriod:         true,
		IntermissionDurationMs:           15 * 60_000,
		MaxPointsPerTrip:                 4,
		LateScoreCorrectionThresholdMs:   2 * 60_000,
		SuddenScoringMinPointsDifference: 150,
		SuddenScoringMaxTrailingPoints:   25,
		SuddenScoringJamDurationMs:       60_000,
		PenaltyDurationMs:                30_000,
		PenaltyStandingCueMs:             10_000,
		TeamTimeouts:                     3,
		OfficialReviewsPerPeriod:         1,
		TeamTimeoutDurationMs:            60_000,
		FoulOutLimit:                     7,
		InjurySitOutJams:                 3,
		MaxInjuriesPerPeriod:             2,
		MaxRosterSize:                    15,
		MinEligibleSkaters:               6,
	}
}

const StandardFlatTrackPresetID = "standard-flat-track"

type RulesetPreset struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Summary string  `json:"summary"`
	Ruleset Ruleset `json:"ruleset"`
}

func RulesetPresets() []RulesetPreset {
	standard := StandardFlatTrackRules()

	junior := standard
	junior.SuddenScoring = true
	junior.InjuryContinuation = true

	sevens := standard
	sevens.Periods = 1
	sevens.PeriodDurationMs = 21 * 60_000
	sevens.TeamTimeouts = 0
	sevens.OfficialReviewsPerPeriod = 0
	sevens.FoulOutLimit = 4
	sevens.MaxRosterSize = 7

	short := standard
	short.PeriodDurationMs = 20 * 60_000
	short.TeamTimeouts = 2

	single := standard
	single.Periods = 1
	single.TeamTimeouts = 2

	return []RulesetPreset{
		{ID: StandardFlatTrackPresetID, Name: "Standard flat track", Summary: "The Rules of Flat Track Roller Derby as played under WFTDA and MRDA.", Ruleset: standard},
		{ID: "jrda-flat-track", Name: "Junior flat track", Summary: "JRDA edition: standard play plus sudden scoring at halftime and resumed jams after injury call-offs.", Ruleset: junior},
		{ID: "sevens", Name: "Roller Derby Sevens", Summary: "One 21-minute period, seven-skater rosters, no team timeouts or official reviews, foul out at 4.", Ruleset: sevens},
		{ID: "short-2x20", Name: "Short format, 2 × 20", Summary: "Tournament short format: two 20-minute periods with two team timeouts.", Ruleset: short},
		{ID: "single-period-30", Name: "Single period, 1 × 30", Summary: "One 30-minute period with two team timeouts.", Ruleset: single},
	}
}

func PresetByID(id string) (RulesetPreset, bool) {
	for _, p := range RulesetPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return RulesetPreset{}, false
}

// ResolveRuleset starts from the named preset, or the standard ruleset for an empty or custom id, then overlays the overrides.
func ResolveRuleset(id string, overrides json.RawMessage) (Ruleset, error) {
	preset, ok := PresetByID(id)
	if !ok {
		preset, _ = PresetByID(StandardFlatTrackPresetID)
	}
	rules := preset.Ruleset
	if len(overrides) > 0 && string(overrides) != "null" {
		if err := json.Unmarshal(overrides, &rules); err != nil {
			return Ruleset{}, err
		}
	}
	if err := rules.Validate(); err != nil {
		return Ruleset{}, err
	}
	return rules, nil
}
