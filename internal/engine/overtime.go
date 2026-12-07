package engine

func (g *Game) StartOvertime(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	// WFTDA 1.5.1: overtime applies when regulation ends tied without a pending injury continuation;
	// if officials already ended the final period early (PhaseRegulationEnded), do not require 0:00 on the stopped clock.
	if g.state.Period != g.rules.Periods || g.state.InOvertime || g.state.InjuryContinuationUpcoming ||
		(g.state.Phase != PhaseRegulationEnded && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) != 0) ||
		g.teamPoints[0] != g.teamPoints[1] {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionStartOvertime)
	switch g.state.Phase {
	case PhaseLineup:
		g.closePeriodAtExpiry()
	case PhaseOfficialTimeout:
		g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
		g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
	case PhaseRegulationEnded:
	default:
		return ErrInvalidTransition
	}
	g.state.InOvertime = true
	g.state.Phase = PhaseLineup
	g.state.LineupClock = ClockAnchor{MaxMs: g.rules.OvertimeLineupDurationMs}.StartAt(serverNowMs)
	g.overtimeLineupStartedAtMs = serverNowMs
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) suddenScoringApplies() bool {
	if !g.rules.SuddenScoring {
		return false
	}
	trailing, leading := min(g.teamPoints[0], g.teamPoints[1]), max(g.teamPoints[0], g.teamPoints[1])
	return leading-trailing >= g.rules.SuddenScoringMinPointsDifference && trailing <= g.rules.SuddenScoringMaxTrailingPoints
}
