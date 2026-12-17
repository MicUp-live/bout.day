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

func (g *Game) SetSuddenScoring(at int64, enabled bool) error {
	if at < g.lastCommandMs {
		return ErrStaleTransition
	}
	// Like CRG's period preparation, never rewrite an already started jam's scoring trips.
	g.undo.push(g.captureUndo(TransitionSetSuddenScoring))
	g.state.InSuddenScoring, g.state.SuddenScoringOverride = enabled, true
	g.lastCommandMs = at
	return nil
}

func (g *Game) suddenScoringApplies() bool {
	if !g.rules.SuddenScoring {
		return false
	}
	trailing, leading := min(g.teamPoints[0], g.teamPoints[1]), max(g.teamPoints[0], g.teamPoints[1])
	return leading-trailing >= g.rules.SuddenScoringMinPointsDifference && trailing <= g.rules.SuddenScoringMaxTrailingPoints
}
