package engine

type Ruleset struct {
	Periods                          int
	PeriodDurationMs                 int64
	JamDurationMs                    int64
	LineupDurationMs                 int64
	OvertimeLineupDurationMs         int64
	PostTimeoutStartLimitMs          int64
	ShortPeriodThresholdMs           int64
	ResetJamNumberEachPeriod         bool
	MaxPointsPerTrip                 int
	LateScoreCorrectionThresholdMs   int64
	SuddenScoring                    bool
	SuddenScoringMinPointsDifference int
	SuddenScoringMaxTrailingPoints   int
	SuddenScoringJamDurationMs       int64
	InjuryContinuation               bool
	PenaltyDurationMs                int64
	TeamTimeouts                     int
	OfficialReviewsPerPeriod         int
	TeamTimeoutDurationMs            int64
	FoulOutLimit                     int
	MaxRosterSize                    int
	MinEligibleSkaters               int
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
		MaxPointsPerTrip:                 4,
		LateScoreCorrectionThresholdMs:   2 * 60_000,
		SuddenScoringMinPointsDifference: 150,
		SuddenScoringMaxTrailingPoints:   25,
		SuddenScoringJamDurationMs:       60_000,
		PenaltyDurationMs:                30_000,
		TeamTimeouts:                     3,
		OfficialReviewsPerPeriod:         1,
		TeamTimeoutDurationMs:            60_000,
		FoulOutLimit:                     7,
		MaxRosterSize:                    15,
		MinEligibleSkaters:               6,
	}
}
