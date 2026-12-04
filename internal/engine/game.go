package engine

import "errors"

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
	Phase                      GamePhase
	Period                     int
	Jam                        int
	PeriodClock                ClockAnchor
	JamClock                   ClockAnchor
	LineupClock                ClockAnchor
	TimeoutClock               ClockAnchor
	NextJamTimeMs              int64
	JamStartLate               bool
	InOvertime                 bool
	InSuddenScoring            bool
	InjuryContinuationUpcoming bool
}

type Game struct {
	rules               Ruleset
	state               GameState
	lastCommandMs       int64
	lastJamEndedAtMs    int64
	timeoutEndedAtMs    int64
	shortPeriodAtJamEnd bool
	periodStatus        periodStatus
	lineupElapsedMs     int64
	jamScores           map[JamID]*jamScore
	jamOrder            []JamID
	teamPoints          [2]int
	previousJamID       JamID
	boxTrips            []BoxTrip
	undo                clockUndo
}

func NewGame(rules Ruleset) (*Game, error) {
	if rules.Periods <= 0 || rules.PeriodDurationMs <= 0 || rules.JamDurationMs <= 0 || rules.LineupDurationMs <= 0 ||
		rules.PostTimeoutStartLimitMs <= 0 || rules.ShortPeriodThresholdMs <= 0 {
		return nil, ErrInvalidRuleset
	}
	if rules.OvertimeLineupDurationMs < 0 || rules.SuddenScoringJamDurationMs < 0 || rules.PenaltyDurationMs < 0 ||
		rules.SuddenScoringMinPointsDifference < 0 || rules.SuddenScoringMaxTrailingPoints < 0 {
		return nil, ErrInvalidRuleset
	}
	if rules.MaxPointsPerTrip < 0 {
		return nil, ErrInvalidTripLimit
	}
	if rules.LateScoreCorrectionThresholdMs < 0 {
		return nil, ErrInvalidScoreCorrectionWindow
	}
	defaults := StandardFlatTrackRules()
	if rules.MaxPointsPerTrip == 0 {
		rules.MaxPointsPerTrip = defaults.MaxPointsPerTrip
	}
	if rules.OvertimeLineupDurationMs == 0 {
		rules.OvertimeLineupDurationMs = defaults.OvertimeLineupDurationMs
	}
	if rules.SuddenScoringJamDurationMs == 0 {
		rules.SuddenScoringJamDurationMs = defaults.SuddenScoringJamDurationMs
	}
	if rules.PenaltyDurationMs == 0 {
		rules.PenaltyDurationMs = defaults.PenaltyDurationMs
	}
	return &Game{
		rules:     rules,
		jamScores: make(map[JamID]*jamScore),
		state: GameState{
			Phase:       PhaseScheduled,
			PeriodClock: countdown(rules.PeriodDurationMs),
			JamClock:    countdown(rules.JamDurationMs),
			LineupClock: ClockAnchor{MaxMs: rules.LineupDurationMs},
		},
	}, nil
}

func (g *Game) State() GameState {
	return g.state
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
	jamGapMs := serverNowMs - g.lastJamEndedAtMs
	requiredGapMs := g.rules.LineupDurationMs
	var lateStart bool
	switch {
	case continuation && (state.Phase == PhaseBetweenPeriods || state.Phase == PhaseRegulationEnded):
	case state.Phase == PhaseScheduled, state.Phase == PhaseBetweenPeriods:
		state.Period++
		if g.rules.ResetJamNumberEachPeriod {
			state.Jam = 0
		}
		state.PeriodClock = countdown(g.rules.PeriodDurationMs).StartAt(serverNowMs)
		if g.suddenScoringApplies() {
			state.InSuddenScoring = true
		}
	case state.Phase == PhaseLineup && state.InOvertime:
		jamGapMs = serverNowMs - state.LineupClock.StartedAtServerMs
		requiredGapMs = g.rules.OvertimeLineupDurationMs
		lateStart = jamGapMs > requiredGapMs
		state.LineupClock = state.LineupClock.StopAt(serverNowMs)
	case state.Phase == PhaseLineup:
		if state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			return ErrInvalidTransition
		}
		lateStart = jamGapMs > g.rules.LineupDurationMs
		state.LineupClock = state.LineupClock.StopAt(serverNowMs)
	case state.Phase == PhaseAfterTimeout:
		lateStart = g.postTimeoutStartLate(serverNowMs)
		// The period clock stays at zero during overtime and is not restarted after the timeout.
		if !state.InOvertime {
			state.PeriodClock = state.PeriodClock.StartAt(serverNowMs)
		}
	default:
		return ErrInvalidTransition
	}
	if state.Phase != PhaseScheduled && jamGapMs < requiredGapMs {
		return ErrLineupInProgress
	}
	jamDurationMs := g.nextJamDurationMs(&state)
	var endedJam *jamScore
	if continuation {
		endedJam = g.jamScores[endedJamID]
		if endedJam == nil || state.JamClock.BaseMs == 0 {
			return ErrInvalidTransition
		}
		jamDurationMs = state.JamClock.BaseMs
		state.InOvertime = state.InOvertime || endedJam.overtime
		state.InjuryContinuationUpcoming = false
	}
	g.commitJam(serverNowMs, state, jamDurationMs, lateStart, endedJam, snapshot)
	return nil
}

func (g *Game) postTimeoutStartLate(serverNowMs int64) bool {
	warningElapsedMs := serverNowMs - g.timeoutEndedAtMs
	gapAtTimeoutEndMs := g.timeoutEndedAtMs - g.lastJamEndedAtMs
	if g.rules.LineupDurationMs-gapAtTimeoutEndMs >= g.rules.PostTimeoutStartLimitMs {
		// If the minimum gap consumes the entire warning window, give officials the window once they can start.
		warningElapsedMs = serverNowMs - g.lastJamEndedAtMs - g.rules.LineupDurationMs
	}
	return warningElapsedMs > g.rules.PostTimeoutStartLimitMs
}

func (g *Game) nextJamDurationMs(state *GameState) int64 {
	jamDurationMs := g.rules.JamDurationMs
	if state.InSuddenScoring && !state.InOvertime {
		jamDurationMs = g.rules.SuddenScoringJamDurationMs
	}
	if state.NextJamTimeMs > 0 {
		jamDurationMs = state.NextJamTimeMs
		state.NextJamTimeMs = 0
	}
	return jamDurationMs
}

func (g *Game) commitJam(serverNowMs int64, state GameState, jamDurationMs int64, lateStart bool, continued *jamScore, snapshot undoSnapshot) {
	state.Jam++
	state.JamClock = countdown(jamDurationMs).StartAt(serverNowMs)
	state.JamStartLate = lateStart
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
	snapshot := g.captureUndo(TransitionEndJam)
	jamEndMs := serverNowMs
	timeExpired := g.state.JamClock.ComputeDisplayMs(serverNowMs) == 0
	if timeExpired {
		jamEndMs = g.state.JamClock.StartedAtServerMs + g.state.JamClock.BaseMs
	}
	if jam := g.jamScores[g.currentJamID()]; !timeExpired && !jam.teams[0].Injury && !jam.teams[1].Injury {
		// Mirrors CRG Team.stopJam: a jam stopped early while a team holds lead is recorded as that team's call-off.
		for i := range jam.teams {
			if jam.teams[i].DisplayLead() {
				jam.teams[i].Calloff = true
			}
		}
	}
	g.lastJamEndedAtMs = jamEndMs
	g.state.JamClock = g.state.JamClock.StopAt(jamEndMs)
	g.stopBoxTimers(jamEndMs)
	g.state.InOvertime = false
	periodRemainingMs := g.state.PeriodClock.ComputeDisplayMs(jamEndMs)
	g.shortPeriodAtJamEnd = periodRemainingMs < g.rules.ShortPeriodThresholdMs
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

func (g *Game) EndPeriod(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	snapshot := g.captureUndo(TransitionEndPeriod)
	switch g.state.Phase {
	case PhaseLineup:
		if g.state.InOvertime || g.state.PeriodClock.ComputeDisplayMs(serverNowMs) != 0 {
			return ErrInvalidTransition
		}
		g.closePeriodAtExpiry()
	case PhaseAfterTimeout:
		if g.state.InOvertime || !g.shortPeriodAtJamEnd {
			return ErrInvalidTransition
		}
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
	}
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
