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
	Phase         GamePhase
	Period        int
	Jam           int
	PeriodClock   ClockAnchor
	JamClock      ClockAnchor
	LineupClock   ClockAnchor
	TimeoutClock  ClockAnchor
	NextJamTimeMs int64
	JamStartLate  bool
}

type Game struct {
	rules               Ruleset
	state               GameState
	lastCommandMs       int64
	lastJamEndedAtMs    int64
	shortPeriodAtJamEnd bool
	periodStatus        periodStatus
	lineupElapsedMs     int64
	jamScores           map[JamID]*jamScore
	teamPoints          [2]int
	previousJamID       JamID
}

func NewGame(rules Ruleset) (*Game, error) {
	if rules.Periods <= 0 || rules.PeriodDurationMs <= 0 || rules.JamDurationMs <= 0 || rules.LineupDurationMs <= 0 ||
		rules.PostTimeoutStartLimitMs <= 0 || rules.ShortPeriodThresholdMs <= 0 {
		return nil, ErrInvalidRuleset
	}
	if rules.MaxPointsPerTrip < 0 {
		return nil, ErrInvalidTripLimit
	}
	if rules.LateScoreCorrectionThresholdMs < 0 {
		return nil, ErrInvalidScoreCorrectionWindow
	}
	if rules.MaxPointsPerTrip == 0 {
		rules.MaxPointsPerTrip = StandardFlatTrackRules().MaxPointsPerTrip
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
	state := g.state
	jamGapMs := serverNowMs - g.lastJamEndedAtMs
	var lateStart bool
	switch state.Phase {
	case PhaseScheduled, PhaseBetweenPeriods:
		state.Period++
		if g.rules.ResetJamNumberEachPeriod {
			state.Jam = 0
		}
		state.PeriodClock = countdown(g.rules.PeriodDurationMs).StartAt(serverNowMs)
	case PhaseLineup:
		if state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			return ErrInvalidTransition
		}
		lateStart = jamGapMs > g.rules.LineupDurationMs
		state.LineupClock = state.LineupClock.StopAt(serverNowMs)
	case PhaseAfterTimeout:
		warningElapsedMs := serverNowMs - g.lastCommandMs
		gapAtTimeoutEndMs := g.lastCommandMs - g.lastJamEndedAtMs
		if g.rules.LineupDurationMs-gapAtTimeoutEndMs >= g.rules.PostTimeoutStartLimitMs {
			// If the minimum gap consumes the entire warning window, give officials the window once they can start.
			warningElapsedMs = jamGapMs - g.rules.LineupDurationMs
		}
		lateStart = warningElapsedMs > g.rules.PostTimeoutStartLimitMs
		state.PeriodClock = state.PeriodClock.StartAt(serverNowMs)
	default:
		return ErrInvalidTransition
	}
	if state.Phase != PhaseScheduled && jamGapMs < g.rules.LineupDurationMs {
		return ErrLineupInProgress
	}
	jamDurationMs := g.rules.JamDurationMs
	if state.NextJamTimeMs > 0 {
		jamDurationMs = state.NextJamTimeMs
		state.NextJamTimeMs = 0
	}
	state.Jam++
	state.JamClock = countdown(jamDurationMs).StartAt(serverNowMs)
	state.JamStartLate = lateStart
	state.Phase = PhaseJam
	g.previousJamID = g.currentJamID()
	g.state = state
	g.jamScores[g.currentJamID()] = &jamScore{teams: [2]TeamJamScore{
		{Trips: make([]TripScore, 1)},
		{Trips: make([]TripScore, 1)},
	}}
	g.periodStatus = periodOpen
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) EndJam(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase != PhaseJam {
		return ErrInvalidTransition
	}
	jamEndMs := serverNowMs
	if g.state.JamClock.ComputeDisplayMs(serverNowMs) == 0 {
		jamEndMs = g.state.JamClock.StartedAtServerMs + g.state.JamClock.BaseMs
	}
	g.lastJamEndedAtMs = jamEndMs
	g.state.JamClock = g.state.JamClock.StopAt(jamEndMs)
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
	return nil
}

func (g *Game) EndPeriod(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	switch g.state.Phase {
	case PhaseLineup:
		if g.state.PeriodClock.ComputeDisplayMs(serverNowMs) != 0 {
			return ErrInvalidTransition
		}
		g.closePeriodAtExpiry()
	case PhaseAfterTimeout:
		if !g.shortPeriodAtJamEnd {
			return ErrInvalidTransition
		}
		g.closePeriod(serverNowMs, periodEndedByOfficials)
	default:
		return ErrInvalidTransition
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) closePeriodAtExpiry() {
	g.closePeriod(g.state.PeriodClock.StartedAtServerMs+g.state.PeriodClock.BaseMs, periodExpired)
}

func (g *Game) closePeriod(endedAtMs int64, status periodStatus) {
	g.stopPlayClocks(endedAtMs)
	g.periodStatus = status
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
