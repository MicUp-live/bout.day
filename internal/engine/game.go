package engine

import (
	"errors"
	"fmt"
	"slices"
)

var (
	ErrInvalidRuleset    = errors.New("period count and clock durations must be positive")
	ErrInvalidTransition = errors.New("transition is unavailable in the current game state")
	ErrStaleTransition   = errors.New("clock transition precedes the last accepted transition")
	ErrLineupInProgress  = errors.New("the configured lineup time has not elapsed")
)

type GamePhase string

const (
	PhaseScheduled       GamePhase = "scheduled"
	PhaseJam             GamePhase = "jam"
	PhaseLineup          GamePhase = "lineup"
	PhaseOfficialTimeout GamePhase = "official_timeout"
	PhaseAfterTimeout    GamePhase = "after_timeout"
	PhaseBetweenPeriods  GamePhase = "between_periods"
	PhaseRegulationEnded GamePhase = "regulation_ended"
)

type periodStatus uint8

const (
	periodOpen periodStatus = iota
	periodExpired
	periodEndedByOfficials
)

type GameState struct {
	Phase        GamePhase
	Period       int
	Jam          int
	PeriodClock  ClockAnchor
	JamClock     ClockAnchor
	LineupClock  ClockAnchor
	TimeoutClock ClockAnchor
	// IntermissionClock counts down between periods for display only; reaching zero changes nothing.
	IntermissionClock          ClockAnchor
	NextJamTimeMs              int64
	JamStartLate               bool
	NoOpposingJammer           bool
	InjuryReported             bool
	InOvertime                 bool
	InSuddenScoring            bool
	SuddenScoringOverride      bool
	InjuryContinuationUpcoming bool
	// TimeoutKind and TimeoutTeam describe the timeout running in PhaseOfficialTimeout; TimeoutTeam is zero for an official timeout.
	TimeoutKind TimeoutKind
	TimeoutTeam TeamSide
	// Indexed by TeamSide-Home.
	Teams [2]TeamTimeouts
}

type TimeoutKind string

const (
	TimeoutNone            TimeoutKind = ""
	TimeoutOfficial        TimeoutKind = "official"
	TimeoutTeam            TimeoutKind = "team"
	TimeoutOfficialReview  TimeoutKind = "official_review"
	TimeoutReviewAsTimeout TimeoutKind = "review_as_timeout"
)

// TeamTimeouts is a team's remaining timeouts for the game and reviews for the period (WFTDA 1.3.1, 1.3.2).
type TeamTimeouts struct {
	TimeoutsLeft int
	ReviewsLeft  int
	// ReviewRetained is set once the team has retained a review this period; the period allows only one.
	ReviewRetained bool
	// ReviewRetainable is set from the start of a review that was not used as a timeout until the next jam starts.
	ReviewRetainable bool
}

type Game struct {
	rules                     Ruleset
	state                     GameState
	lastCommandMs             int64
	lastJamEndedAtMs          int64
	timeoutEndedAtMs          int64
	overtimeLineupStartedAtMs int64
	shortPeriodAtJamEnd       bool
	// periodEndDeclined is set when a team timeout or review starts after the last jam, so EndPeriod cannot close a period the teams already chose to continue (WFTDA 1.3, 1.3.3).
	periodEndDeclined bool
	periodStatus      periodStatus
	lineupElapsedMs   int64
	jamScores         map[JamID]*jamScore
	jamOrder          []JamID
	teamPoints        [2]int
	previousJamID     JamID
	boxTrips          []BoxTrip
	rosters           [2][]Skater
	unrostered        [2]map[string]unrosteredStatus
	lineups           map[JamID][2]jamLineup
	penalties         [2][]PenaltyRecord
	nextPenaltyID     int
	undo              clockUndo
}

// Upper bounds keep a typo or crafted payload from freezing a browser: the scorekeeper grid renders one button per
// point of a trip and the scoreboard one pip per timeout or review. Every preset sits far below them.
const (
	maxRulesetPeriods   = 9
	maxRulesetLongClock = 3 * 60 * 60_000
	maxRulesetClockMs   = 60 * 60_000
	maxRulesetAllowance = 20
	maxRulesetSkaters   = 50
	maxRulesetPoints    = 1000
	maxRulesetTripCap   = 20
)

// RulesetFieldError names the ruleset key that failed validation; it unwraps to the sentinel callers match on.
type RulesetFieldError struct {
	Key      string
	Min, Max int64
	Kind     error
}

func (e *RulesetFieldError) Error() string {
	return fmt.Sprintf("%s must be between %d and %d", e.Key, e.Min, e.Max)
}

func (e *RulesetFieldError) Unwrap() error { return e.Kind }

type rulesetBound struct {
	key      string
	value    int64
	min, max int64
	kind     error
}

func (rules Ruleset) bounds() []rulesetBound {
	suddenJamMin := int64(0)
	if rules.SuddenScoring {
		suddenJamMin = 1
	}
	return []rulesetBound{
		{"periods", int64(rules.Periods), 1, maxRulesetPeriods, ErrInvalidRuleset},
		{"period_duration_ms", rules.PeriodDurationMs, 1, maxRulesetLongClock, ErrInvalidRuleset},
		{"jam_duration_ms", rules.JamDurationMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"lineup_duration_ms", rules.LineupDurationMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"overtime_lineup_duration_ms", rules.OvertimeLineupDurationMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"post_timeout_start_limit_ms", rules.PostTimeoutStartLimitMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"short_period_threshold_ms", rules.ShortPeriodThresholdMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"penalty_duration_ms", rules.PenaltyDurationMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"team_timeout_duration_ms", rules.TeamTimeoutDurationMs, 1, maxRulesetClockMs, ErrInvalidRuleset},
		{"sudden_scoring_jam_duration_ms", rules.SuddenScoringJamDurationMs, suddenJamMin, maxRulesetClockMs, ErrInvalidRuleset},
		{"team_timeouts", int64(rules.TeamTimeouts), 0, maxRulesetAllowance, ErrInvalidRuleset},
		{"official_reviews_per_period", int64(rules.OfficialReviewsPerPeriod), 0, maxRulesetAllowance, ErrInvalidRuleset},
		{"sudden_scoring_min_points_difference", int64(rules.SuddenScoringMinPointsDifference), 0, maxRulesetPoints, ErrInvalidRuleset},
		{"sudden_scoring_max_trailing_points", int64(rules.SuddenScoringMaxTrailingPoints), 0, maxRulesetPoints, ErrInvalidRuleset},
		{"foul_out_limit", int64(rules.FoulOutLimit), 0, maxRulesetAllowance, ErrInvalidRuleset},
		{"max_roster_size", int64(rules.MaxRosterSize), 0, maxRulesetSkaters, ErrInvalidRuleset},
		{"min_eligible_skaters", int64(rules.MinEligibleSkaters), 0, maxRulesetSkaters, ErrInvalidRuleset},
		{"max_points_per_trip", int64(rules.MaxPointsPerTrip), 0, maxRulesetTripCap, ErrInvalidTripLimit},
		{"late_score_correction_threshold_ms", rules.LateScoreCorrectionThresholdMs, 0, maxRulesetLongClock, ErrInvalidScoreCorrectionWindow},
		{"penalty_standing_cue_ms", rules.PenaltyStandingCueMs, 0, min(rules.PenaltyDurationMs, maxRulesetClockMs), ErrInvalidRuleset},
		{"injury_sit_out_jams", int64(rules.InjurySitOutJams), 0, maxRulesetAllowance, ErrInvalidRuleset},
		{"max_injuries_per_period", int64(rules.MaxInjuriesPerPeriod), 0, maxRulesetAllowance, ErrInvalidRuleset},
		{"intermission_duration_ms", rules.IntermissionDurationMs, 0, maxRulesetLongClock, ErrInvalidRuleset},
	}
}

// Validate returns a *RulesetFieldError naming the first field outside its allowed range.
func (rules Ruleset) Validate() error {
	for _, b := range rules.bounds() {
		if b.value < b.min || b.value > b.max {
			return &RulesetFieldError{Key: b.key, Min: b.min, Max: b.max, Kind: b.kind}
		}
	}
	return nil
}

func NewGame(rules Ruleset) (*Game, error) {
	if err := rules.Validate(); err != nil {
		return nil, err
	}
	return &Game{
		rules:     rules,
		jamScores: make(map[JamID]*jamScore),
		state: GameState{
			Phase:       PhaseScheduled,
			PeriodClock: countdown(rules.PeriodDurationMs),
			JamClock:    countdown(rules.JamDurationMs),
			LineupClock: ClockAnchor{MaxMs: rules.LineupDurationMs},
			Teams: [2]TeamTimeouts{
				{TimeoutsLeft: rules.TeamTimeouts, ReviewsLeft: rules.OfficialReviewsPerPeriod},
				{TimeoutsLeft: rules.TeamTimeouts, ReviewsLeft: rules.OfficialReviewsPerPeriod},
			},
		},
	}, nil
}

func (g *Game) Rules() Ruleset {
	return g.rules
}

func (g *Game) State() GameState {
	return g.state
}

func (g *Game) JamIDs() []JamID {
	return slices.Clone(g.jamOrder)
}

func (g *Game) StartJam(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	before := *g
	if err := g.startJam(serverNowMs); err != nil {
		// A continuation can realize the period's expiry before its own checks fail; a refused start must leave no trace.
		*g = before
		return err
	}
	return nil
}

func (g *Game) startJam(serverNowMs int64) error {
	snapshot := g.captureUndo(TransitionStartJam)
	continuation := g.state.InjuryContinuationUpcoming
	if continuation && g.state.Phase == PhaseLineup && !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
		// Period expiry is realized lazily; closing here is what any other command would observe first.
		g.closePeriodAtExpiry()
	}
	state := g.state
	endedJamID := g.currentJamID()
	lateStart, err := g.advancePhaseForJamStart(serverNowMs, &state, continuation)
	if err != nil {
		return err
	}
	// Officials enforce lineup timing on the track; never block StartJam if the whistle blows early.
	jamDurationMs := g.nextJamDurationMs(&state)
	var endedJam *jamScore
	if continuation {
		endedJam = g.applyContinuationJam(&state, endedJamID)
		if endedJam != nil && state.JamClock.BaseMs > 0 {
			jamDurationMs = state.JamClock.BaseMs
		}
	}
	g.commitJam(serverNowMs, state, jamDurationMs, lateStart, endedJam, snapshot)
	return nil
}

func resumePeriodClock(serverNowMs int64, state *GameState) {
	if !state.InOvertime && state.PeriodClock.BaseMs > 0 {
		state.PeriodClock = state.PeriodClock.StartAt(serverNowMs)
	}
}

func (g *Game) advancePhaseForJamStart(serverNowMs int64, state *GameState, continuation bool) (bool, error) {
	switch {
	case continuation && (state.Phase == PhaseBetweenPeriods || state.Phase == PhaseRegulationEnded):
		return false, nil
	case state.Phase == PhaseScheduled, state.Phase == PhaseBetweenPeriods:
		state.Period++
		state.IntermissionClock = ClockAnchor{}
		if g.rules.ResetJamNumberEachPeriod {
			state.Jam = 0
		}
		state.PeriodClock = countdown(g.rules.PeriodDurationMs).StartAt(serverNowMs)
		if !state.SuddenScoringOverride && g.suddenScoringApplies() {
			state.InSuddenScoring = true
		}
		return false, nil
	case state.Phase == PhaseLineup && state.InOvertime:
		lateStart := serverNowMs-state.LineupClock.StartedAtServerMs > g.rules.OvertimeLineupDurationMs
		state.LineupClock = state.LineupClock.StopAt(serverNowMs)
		return lateStart, nil
	case state.Phase == PhaseLineup:
		lateStart := serverNowMs-g.lastJamEndedAtMs > g.rules.LineupDurationMs
		state.LineupClock = state.LineupClock.StopAt(serverNowMs)
		if state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			state.PeriodClock = state.PeriodClock.StopAt(serverNowMs)
		}
		return lateStart, nil
	case state.Phase == PhaseOfficialTimeout:
		state.TimeoutClock = state.TimeoutClock.StopAt(serverNowMs)
		state.TimeoutKind, state.TimeoutTeam = TimeoutNone, 0
		if state.Period == 0 {
			state.Period = 1
			state.PeriodClock = countdown(g.rules.PeriodDurationMs).StartAt(serverNowMs)
		} else {
			resumePeriodClock(serverNowMs, state)
		}
		return false, nil
	case state.Phase == PhaseAfterTimeout:
		// The period clock stays at zero during overtime and is not restarted after the timeout.
		resumePeriodClock(serverNowMs, state)
		return g.postTimeoutStartLate(serverNowMs), nil
	case state.Phase == PhaseRegulationEnded:
		resumePeriodClock(serverNowMs, state)
		return false, nil
	default:
		return false, ErrInvalidTransition
	}
}

func (g *Game) applyContinuationJam(state *GameState, endedJamID JamID) *jamScore {
	state.InjuryContinuationUpcoming = false
	endedJam := g.jamScores[endedJamID]
	if endedJam == nil {
		return nil
	}
	state.InOvertime = state.InOvertime || endedJam.overtime
	return endedJam
}

func (g *Game) postTimeoutStartLate(serverNowMs int64) bool {
	lineupStartMs, lineupDurationMs := g.lastJamEndedAtMs, g.rules.LineupDurationMs
	if g.state.InOvertime {
		lineupStartMs, lineupDurationMs = g.overtimeLineupStartedAtMs, g.rules.OvertimeLineupDurationMs
	}
	warningElapsedMs := serverNowMs - g.timeoutEndedAtMs
	gapAtTimeoutEndMs := g.timeoutEndedAtMs - lineupStartMs
	if lineupDurationMs-gapAtTimeoutEndMs > g.rules.PostTimeoutStartLimitMs {
		// If the minimum gap consumes the entire warning window, give officials the window once they can start.
		warningElapsedMs = serverNowMs - lineupStartMs - lineupDurationMs
	}
	return warningElapsedMs > g.rules.PostTimeoutStartLimitMs
}

func (g *Game) nextJamDurationMs(state *GameState) int64 {
	jamDurationMs := g.rules.JamDurationMs
	if state.InSuddenScoring && !state.InOvertime && g.rules.SuddenScoringJamDurationMs > 0 {
		jamDurationMs = g.rules.SuddenScoringJamDurationMs
	}
	if state.NextJamTimeMs > 0 {
		jamDurationMs = state.NextJamTimeMs
		state.NextJamTimeMs = 0
	}
	return jamDurationMs
}

func (g *Game) commitJam(serverNowMs int64, state GameState, jamDurationMs int64, lateStart bool, continued *jamScore, snapshot undoSnapshot) {
	if state.Period != g.state.Period {
		g.resetPeriodInjuries()
	}
	for i := range state.Teams {
		state.Teams[i].ReviewRetainable = false
		if state.Period != g.state.Period {
			// Reviews belong to the period, so the new period's first jam is where they reset; a review in the 30 seconds after the final jam still counts against the period that ended.
			state.Teams[i].ReviewsLeft = g.rules.OfficialReviewsPerPeriod
			state.Teams[i].ReviewRetained = false
		}
	}
	state.Jam++
	state.JamClock = countdown(jamDurationMs).StartAt(serverNowMs)
	state.JamStartLate = lateStart
	state.NoOpposingJammer, state.InjuryReported = false, false
	state.Phase = PhaseJam
	g.previousJamID = g.currentJamID()
	g.state = state
	jam := newJamScore(state.InOvertime || state.InSuddenScoring, state.InOvertime, continued)
	g.jamScores[g.currentJamID()] = jam
	g.jamOrder = append(g.jamOrder, g.currentJamID())
	g.periodStatus = periodOpen
	g.startBoxTimers(serverNowMs)
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
}

func (g *Game) EndJam(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase != PhaseJam {
		return ErrInvalidTransition
	}
	g.endJam(serverNowMs)
	return nil
}

func (g *Game) endJam(serverNowMs int64) {
	g.endJamWithSnapshot(serverNowMs, g.captureUndo(TransitionEndJam))
}

func (g *Game) endJamWithSnapshot(serverNowMs int64, snapshot undoSnapshot) {
	jamEndMs := serverNowMs
	timeExpired := g.state.JamClock.ComputeDisplayMs(serverNowMs) == 0
	if timeExpired {
		jamEndMs = g.state.JamClock.StartedAtServerMs + g.state.JamClock.BaseMs
	}
	// JamLine delta from CRG Team.stopJam: ending a jam only controls clocks and never auto-records Calloff on the scorekeeper's sheet.
	g.lastJamEndedAtMs = jamEndMs
	g.state.JamClock = g.state.JamClock.StopAt(jamEndMs)
	g.stopBoxTimers(jamEndMs)
	g.advanceInjurySitOuts(g.currentJamID())
	g.state.InOvertime = false
	periodRemainingMs := g.state.PeriodClock.ComputeDisplayMs(jamEndMs)
	g.shortPeriodAtJamEnd = periodRemainingMs < g.rules.ShortPeriodThresholdMs
	g.periodEndDeclined = false
	g.lineupElapsedMs = 0
	if periodRemainingMs == 0 {
		g.closePeriod(jamEndMs, periodExpired)
	} else {
		g.state.LineupClock = ClockAnchor{MaxMs: min(g.rules.LineupDurationMs, periodRemainingMs)}.StartAt(jamEndMs)
		g.state.Phase = PhaseLineup
		if g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			g.closePeriodAtExpiry()
		}
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
}

func (g *Game) FinishEarly(at int64) error {
	if at < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase == PhaseJam {
		g.endJam(at)
	}
	g.stopPlayClocks(at)
	g.state.TimeoutClock = g.state.TimeoutClock.StopAt(at)
	g.state.IntermissionClock = g.state.IntermissionClock.StopAt(at)
	g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
	g.state.Phase, g.state.InOvertime = PhaseRegulationEnded, false
	g.lastCommandMs = at
	return nil
}

func (g *Game) EndPeriod(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	snapshot := g.captureUndo(TransitionEndPeriod)
	switch g.state.Phase {
	case PhaseLineup:
		if !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			g.closePeriodAtExpiry()
		} else {
			g.closePeriod(serverNowMs, periodEndedByOfficials)
		}
	case PhaseOfficialTimeout:
		g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
		g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
		g.closePeriod(serverNowMs, periodEndedByOfficials)
	case PhaseAfterTimeout:
		g.closePeriod(serverNowMs, periodEndedByOfficials)
	default:
		return ErrInvalidTransition
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) closePeriodAtExpiry() {
	g.closePeriod(g.state.PeriodClock.StartedAtServerMs+g.state.PeriodClock.BaseMs, periodExpired)
}

func (g *Game) closePeriod(endedAtMs int64, status periodStatus) {
	g.stopPlayClocks(endedAtMs)
	g.periodStatus = status
	g.state.InOvertime = false
	g.state.Phase = PhaseBetweenPeriods
	if g.state.Period == g.rules.Periods {
		g.state.Phase = PhaseRegulationEnded
	} else if g.rules.IntermissionDurationMs > 0 {
		g.state.IntermissionClock = countdown(g.rules.IntermissionDurationMs).StartAt(endedAtMs)
	}
}

// ReplaceRules swaps the ruleset before the first jam; rosters carry over while clocks, timeout allowances and undo history restart.
func (g *Game) ReplaceRules(rules Ruleset) error {
	if g.state.Phase != PhaseScheduled || len(g.jamOrder) > 0 {
		return ErrInvalidTransition
	}
	fresh, err := NewGame(rules)
	if err != nil {
		return err
	}
	g.rules = rules
	g.state = fresh.state
	g.undo = clockUndo{}
	return nil
}

func (g *Game) stopPlayClocks(stoppedAtMs int64) {
	if g.state.LineupClock.Running {
		g.lineupElapsedMs = stoppedAtMs - g.state.LineupClock.StartedAtServerMs
	}
	g.state.LineupClock = g.state.LineupClock.StopAt(stoppedAtMs)
	g.state.PeriodClock = g.state.PeriodClock.StopAt(stoppedAtMs)
}

func countdown(durationMs int64) ClockAnchor {
	return ClockAnchor{BaseMs: durationMs, MaxMs: durationMs, CountDown: true}
}
