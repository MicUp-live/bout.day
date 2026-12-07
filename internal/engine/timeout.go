package engine

import "errors"

var ErrInvalidClockTime = errors.New("clock time is outside the allowed range")

// WFTDA 1.3.2: after the final jam of a period an Official Review may be requested within 30 seconds of the jam's conclusion.
const officialReviewWindowMs = 30_000

var (
	ErrNoTimeoutsRemaining = errors.New("the team has no timeouts remaining")
	ErrNoReviewsRemaining  = errors.New("the team has no official reviews remaining this period")
	ErrReviewNotRetainable = errors.New("the team's review cannot be retained")
)

func (g *Game) StartOfficialTimeout(serverNowMs int64) error {
	return g.startTimeout(serverNowMs, TimeoutOfficial, 0, "")
}

func (g *Game) StartTeamTimeout(serverNowMs int64, team TeamSide) error {
	return g.StartTeamTimeoutFor(serverNowMs, team, "")
}

func (g *Game) StartTeamTimeoutFor(serverNowMs int64, team TeamSide, requesterSkaterID string) error {
	return g.startTimeout(serverNowMs, TimeoutTeam, team, requesterSkaterID)
}

func (g *Game) StartOfficialReview(serverNowMs int64, team TeamSide) error {
	return g.StartOfficialReviewFor(serverNowMs, team, "")
}

func (g *Game) StartOfficialReviewFor(serverNowMs int64, team TeamSide, requesterSkaterID string) error {
	return g.startTimeout(serverNowMs, TimeoutOfficialReview, team, requesterSkaterID)
}

// WFTDA 1.3.2: a team may elect to use a review as a 60 second timeout, in which case the review is not retained.
func (g *Game) UseOfficialReviewAsTimeout(serverNowMs int64, team TeamSide) error {
	return g.UseOfficialReviewAsTimeoutFor(serverNowMs, team, "")
}

func (g *Game) UseOfficialReviewAsTimeoutFor(serverNowMs int64, team TeamSide, requesterSkaterID string) error {
	return g.startTimeout(serverNowMs, TimeoutReviewAsTimeout, team, requesterSkaterID)
}

func (g *Game) startTimeout(serverNowMs int64, kind TimeoutKind, team TeamSide, requesterSkaterID string) error {
	if err := g.validateTimeoutStart(serverNowMs, kind, team, requesterSkaterID); err != nil {
		return err
	}
	lineupExpired := g.state.Phase == PhaseLineup && !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0
	if err := g.validateTimeoutTiming(serverNowMs, kind, lineupExpired); err != nil {
		return err
	}
	if err := g.validateTimeoutBudget(kind, team); err != nil {
		return err
	}

	snapshot := g.captureUndo(TransitionStartTimeout)
	if kind != TimeoutOfficial {
		// Clear now, not at the end of the timeout, so a later official timeout cannot restore EndPeriod after the team already called.
		g.periodEndDeclined = true
	}
	if g.state.Phase == PhaseLineup {
		if lineupExpired {
			g.closePeriodAtExpiry()
		} else {
			g.stopPlayClocks(serverNowMs)
		}
	}
	g.applyTimeoutStart(serverNowMs, kind, team, snapshot)
	return nil
}

func (g *Game) validateTimeoutStart(serverNowMs int64, kind TimeoutKind, team TeamSide, requesterSkaterID string) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if kind != TimeoutOfficial && team != Home && team != Away {
		return ErrUnknownTeam
	}
	switch g.state.Phase {
	case PhaseLineup, PhaseAfterTimeout, PhaseBetweenPeriods, PhaseRegulationEnded:
	default:
		return ErrInvalidTransition
	}
	if kind != TimeoutOfficial {
		return g.validateTimeoutRequester(team, requesterSkaterID)
	}
	return nil
}

func (g *Game) validateTimeoutTiming(serverNowMs int64, kind TimeoutKind, lineupExpired bool) error {
	periodClosed := g.state.Phase == PhaseBetweenPeriods || g.state.Phase == PhaseRegulationEnded || lineupExpired
	switch kind {
	case TimeoutTeam, TimeoutReviewAsTimeout:
		// WFTDA 1.3.1 and 1.3.2 give no timeout after the period has ended, and an ended period is not reopened by one.
		if periodClosed {
			return ErrInvalidTransition
		}
	case TimeoutOfficialReview:
		if periodClosed && serverNowMs-g.lastJamEndedAtMs > officialReviewWindowMs {
			return ErrInvalidTransition
		}
	}
	return nil
}

func (g *Game) validateTimeoutBudget(kind TimeoutKind, team TeamSide) error {
	if kind == TimeoutOfficial {
		return nil
	}
	teams := g.state.Teams[team-Home]
	switch kind {
	case TimeoutTeam:
		if teams.TimeoutsLeft < 1 {
			return ErrNoTimeoutsRemaining
		}
	case TimeoutOfficialReview, TimeoutReviewAsTimeout:
		if teams.ReviewsLeft < 1 {
			return ErrNoReviewsRemaining
		}
	}
	return nil
}

func (g *Game) applyTimeoutStart(serverNowMs int64, kind TimeoutKind, team TeamSide, snapshot undoSnapshot) {
	clock := ClockAnchor{}
	switch kind {
	case TimeoutTeam:
		g.state.Teams[team-Home].TimeoutsLeft--
		clock = countdown(g.rules.TeamTimeoutDurationMs)
	case TimeoutOfficialReview:
		g.state.Teams[team-Home].ReviewsLeft--
		g.state.Teams[team-Home].ReviewRetainable = true
	case TimeoutReviewAsTimeout:
		g.state.Teams[team-Home].ReviewsLeft--
		g.state.Teams[team-Home].ReviewRetainable = false
		clock = countdown(g.rules.TeamTimeoutDurationMs)
	}
	g.state.TimeoutKind, g.state.TimeoutTeam = kind, team
	g.state.TimeoutClock = clock.StartAt(serverNowMs)
	g.state.Phase = PhaseOfficialTimeout
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
}

// A retained review is restored to the team (WFTDA 1.3.2); the rule allows retaining once per period and never for a review used as a timeout. The retain is a clock-undo transition so undo restores the count with the rest of the state.
func (g *Game) SetOfficialReviewRetained(serverNowMs int64, team TeamSide, retained bool) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	teams := &g.state.Teams[team-Home]
	if !retained {
		// CRG lets the flag be cleared again; a retain is a Head Referee finding, so it is only taken back by undo.
		if teams.ReviewRetained {
			return ErrReviewNotRetainable
		}
		g.lastCommandMs = serverNowMs
		return nil
	}
	if teams.ReviewRetained || !teams.ReviewRetainable {
		return ErrReviewNotRetainable
	}
	snapshot := g.captureUndo(TransitionRetainOfficialReview)
	teams.ReviewRetained = true
	teams.ReviewRetainable = false
	teams.ReviewsLeft++
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) EndOfficialTimeout(serverNowMs int64) error {
	return g.EndTimeout(serverNowMs)
}

// EndTimeout ends whichever timeout is running; the rolling whistle that ends it does not depend on who called it (WFTDA 1.3).
func (g *Game) EndTimeout(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase != PhaseOfficialTimeout {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionEndTimeout)
	g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
	g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
	// WFTDA 1.5.1 treats overtime as an extension of the last period, so a timeout during the overtime lineup must not close the period or clear InOvertime.
	if !g.state.InOvertime {
		status := g.periodStatus
		if status == periodOpen && g.state.PeriodClock.BaseMs == 0 {
			status = periodExpired
		}
		if status != periodOpen {
			g.closePeriod(serverNowMs, status)
			g.lastCommandMs = serverNowMs
			g.undo.push(snapshot)
			return nil
		}
	}
	g.state.Phase = PhaseAfterTimeout
	g.timeoutEndedAtMs = serverNowMs
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) SetPeriodClock(serverNowMs, remainingMs int64) error {
	if err := g.checkClockSetting(serverNowMs, g.state.PeriodClock); err != nil {
		return err
	}
	if g.state.Phase == PhaseScheduled || g.state.Period == 0 {
		return ErrInvalidTransition
	}
	if remainingMs < 0 || remainingMs > g.rules.PeriodDurationMs {
		return ErrInvalidClockTime
	}
	// WFTDA 1.5.1 keeps the period clock at zero during overtime. Setting it here would leave a stopped non-zero clock that later jams never restart.
	if g.state.InOvertime {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionSetPeriodClock)
	g.state.PeriodClock.BaseMs = remainingMs
	g.state.PeriodClock.MaxMs = max(g.state.PeriodClock.MaxMs, remainingMs)
	// The entered time is the stopped-clock value, so the jam-end reading also includes elapsed lineup.
	g.shortPeriodAtJamEnd = g.lineupElapsedMs < g.rules.ShortPeriodThresholdMs-remainingMs
	if g.periodStatus == periodExpired && remainingMs > 0 {
		g.periodStatus = periodOpen
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) SetNextJamClock(serverNowMs, remainingMs int64) error {
	if err := g.checkClockSetting(serverNowMs, g.state.JamClock); err != nil {
		return err
	}
	if g.state.InjuryContinuationUpcoming {
		return ErrInvalidTransition
	}
	if remainingMs <= 0 || remainingMs > g.rules.JamDurationMs {
		return ErrInvalidClockTime
	}
	snapshot := g.captureUndo(TransitionSetNextJamClock)
	g.state.NextJamTimeMs = remainingMs
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) checkClockSetting(serverNowMs int64, clock ClockAnchor) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase != PhaseOfficialTimeout || clock.Running {
		return ErrInvalidTransition
	}
	return nil
}
