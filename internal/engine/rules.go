package engine

type Ruleset struct {
	Periods                        int
	PeriodDurationMs               int64
	JamDurationMs                  int64
	LineupDurationMs               int64
	PostTimeoutStartLimitMs        int64
	ShortPeriodThresholdMs         int64
	ResetJamNumberEachPeriod       bool
	MaxPointsPerTrip               int
	LateScoreCorrectionThresholdMs int64
}

func StandardFlatTrackRules() Ruleset {
	return Ruleset{
		Periods:                        2,
		PeriodDurationMs:               30 * 60_000,
		JamDurationMs:                  2 * 60_000,
		LineupDurationMs:               30_000,
		PostTimeoutStartLimitMs:        30_000,
		ShortPeriodThresholdMs:         30_000,
		ResetJamNumberEachPeriod:       true,
		MaxPointsPerTrip:               4,
		LateScoreCorrectionThresholdMs: 2 * 60_000,
	}
}
