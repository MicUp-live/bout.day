package engine

import "errors"

var ErrInvalidClockTime = errors.New("clock time is outside the allowed range")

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

func (g *Game) startTimeout(serverNowMs int64, kind TimeoutKind, team TeamSide, _ string) error {
	if err := g.validateTimeoutStart(serverNowMs, kind, team); err != nil {
		return err
	}
	lineupExpired := g.state.Phase == PhaseLineup && !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0

	snapshot := g.captureUndo(TransitionStartTimeout)
	if kind != TimeoutOfficial {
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

func (g *Game) validateTimeoutStart(serverNowMs int64, kind TimeoutKind, team TeamSide) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if kind != TimeoutOfficial && team != Home && team != Away {
		return ErrUnknownTeam
	}
	if g.state.Phase == PhaseJam {
		return ErrInvalidTransition
	}
	return nil
}

func (g *Game) applyTimeoutStart(serverNowMs int64, kind TimeoutKind, team TeamSide, snapshot undoSnapshot) {
	clock := ClockAnchor{}
	switch kind {
	case TimeoutTeam:
		if g.state.Teams[team-Home].TimeoutsLeft > 0 {
			g.state.Teams[team-Home].TimeoutsLeft--
		}
		clock = countdown(g.rules.TeamTimeoutDurationMs)
	case TimeoutOfficialReview:
		if g.state.Teams[team-Home].ReviewsLeft > 0 {
			g.state.Teams[team-Home].ReviewsLeft--
		}
		g.state.Teams[team-Home].ReviewRetainable = true
	case TimeoutReviewAsTimeout:
		if g.state.Teams[team-Home].ReviewsLeft > 0 {
			g.state.Teams[team-Home].ReviewsLeft--
		}
		g.state.Teams[team-Home].ReviewRetainable = false
		clock = countdown(g.rules.TeamTimeoutDurationMs)
	}
	g.state.TimeoutKind, g.state.TimeoutTeam = kind, team
	g.state.TimeoutClock = clock.StartAt(serverNowMs)
	g.state.Phase = PhaseOfficialTimeout
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
}

func (g *Game) SetOfficialReviewRetained(serverNowMs int64, team TeamSide, retained bool) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	teams := &g.state.Teams[team-Home]
	if teams.ReviewRetained == retained {
		g.lastCommandMs = serverNowMs
		return nil
	}
	snapshot := g.captureUndo(TransitionRetainOfficialReview)
	teams.ReviewRetained = retained
	if retained {
		teams.ReviewRetainable = false
		teams.ReviewsLeft++
	} else if teams.ReviewsLeft > 0 {
		teams.ReviewsLeft--
	}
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
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if remainingMs < 0 {
		return ErrInvalidClockTime
	}
	snapshot := g.captureUndo(TransitionSetPeriodClock)
	g.state.PeriodClock.BaseMs = remainingMs
	g.state.PeriodClock.MaxMs = max(g.state.PeriodClock.MaxMs, remainingMs)
	if g.state.PeriodClock.Running {
		g.state.PeriodClock.StartedAtServerMs = serverNowMs
	}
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
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if remainingMs <= 0 {
		return ErrInvalidClockTime
	}
	snapshot := g.captureUndo(TransitionSetNextJamClock)
	g.state.InjuryContinuationUpcoming = false
	g.state.NextJamTimeMs = remainingMs
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}
