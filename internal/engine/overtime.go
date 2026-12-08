package engine

func (g *Game) StartOvertime(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseJam {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionStartOvertime)
	switch g.state.Phase {
	case PhaseLineup:
		if !g.state.InOvertime && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) == 0 {
			g.closePeriodAtExpiry()
		} else {
			g.stopPlayClocks(serverNowMs)
		}
	case PhaseOfficialTimeout:
		g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
		g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
	case PhaseAfterTimeout, PhaseBetweenPeriods, PhaseRegulationEnded:
	}
	g.state.InjuryContinuationUpcoming = false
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
