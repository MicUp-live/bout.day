package engine

import "errors"

var ErrInvalidClockTime = errors.New("clock time is outside the allowed range")

func (g *Game) StartOfficialTimeout(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	snapshot := g.captureUndo(TransitionStartTimeout)
	switch g.state.Phase {
	case PhaseLineup:
		if !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			g.closePeriodAtExpiry()
		} else {
			g.stopPlayClocks(serverNowMs)
		}
	case PhaseScheduled, PhaseAfterTimeout, PhaseBetweenPeriods, PhaseRegulationEnded:
	default:
		return ErrInvalidTransition
	}
	g.state.TimeoutClock = (ClockAnchor{}).StartAt(serverNowMs)
	g.state.Phase = PhaseOfficialTimeout
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) EndOfficialTimeout(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase != PhaseOfficialTimeout {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionEndTimeout)
	g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
	if g.state.Period == 0 {
		// No jam or lineup has happened yet, so there is no period to close and no post-timeout start window (WFTDA 1.3, glossary Lineup Time).
		g.state.Phase = PhaseScheduled
		g.lastCommandMs = serverNowMs
		g.undo.push(snapshot)
		return nil
	}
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
	if remainingMs < 0 {
		return ErrInvalidClockTime
	}
	// WFTDA 1.5.1 keeps the period clock at zero during overtime. Setting it here would leave a stopped non-zero clock that later jams never restart.
	if g.state.InOvertime {
		return ErrInvalidTransition
	}
	g.state.PeriodClock.BaseMs = remainingMs
	g.state.PeriodClock.MaxMs = max(g.state.PeriodClock.MaxMs, remainingMs)
	// The entered time is the stopped-clock value, so the jam-end reading also includes elapsed lineup.
	g.shortPeriodAtJamEnd = g.lineupElapsedMs < g.rules.ShortPeriodThresholdMs-remainingMs
	if g.periodStatus == periodExpired && remainingMs > 0 {
		g.periodStatus = periodOpen
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) SetNextJamClock(serverNowMs, remainingMs int64) error {
	if err := g.checkClockSetting(serverNowMs, g.state.JamClock); err != nil {
		return err
	}
	if remainingMs <= 0 || remainingMs > g.rules.JamDurationMs {
		return ErrInvalidClockTime
	}
	g.state.NextJamTimeMs = remainingMs
	g.lastCommandMs = serverNowMs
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
