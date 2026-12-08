package engine

// StartAdditionalJam records the Head Referee's decision to run another jam. It stays in the current period and takes its form from the jam that ended.
func (g *Game) StartAdditionalJam(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	before := *g
	if err := g.startAdditionalJam(serverNowMs); err != nil {
		// Realizing a lazily expired period happens before the last check; a refused command must leave no trace.
		*g = before
		return err
	}
	return nil
}

func (g *Game) startAdditionalJam(serverNowMs int64) error {
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseJam {
		return ErrInvalidTransition
	}
	ended := g.jamScores[g.currentJamID()]
	remainingMs := g.state.PeriodClock.ComputeDisplayMs(serverNowMs)
	snapshot := g.captureUndo(TransitionStartAdditionalJam)
	switch g.state.Phase {
	case PhaseLineup:
		if !g.state.InOvertime && remainingMs == 0 {
			g.closePeriodAtExpiry()
		} else {
			g.state.LineupClock = g.state.LineupClock.StopAt(serverNowMs)
		}
	case PhaseOfficialTimeout:
		g.state.TimeoutClock = g.state.TimeoutClock.StopAt(serverNowMs)
		g.state.TimeoutKind, g.state.TimeoutTeam = TimeoutNone, 0
	}
	state := g.state
	state.InjuryContinuationUpcoming = false
	if ended != nil && ended.overtime {
		// The 60-second overtime lineup is part of an overtime jam's form (WFTDA 1.5.1); the operator starts the jam from it as usual.
		state.InOvertime = true
		state.Phase = PhaseLineup
		state.LineupClock = ClockAnchor{MaxMs: g.rules.OvertimeLineupDurationMs}.StartAt(serverNowMs)
		g.state = state
		g.overtimeLineupStartedAtMs = serverNowMs
		g.periodStatus = periodOpen
		g.lastCommandMs = serverNowMs
		g.undo.push(snapshot)
		return nil
	}
	if !state.InOvertime && !state.PeriodClock.Running && remainingMs > 0 {
		state.PeriodClock = state.PeriodClock.StartAt(serverNowMs)
	}
	g.commitJam(serverNowMs, state, g.nextJamDurationMs(&state), false, nil, snapshot)
	return nil
}
