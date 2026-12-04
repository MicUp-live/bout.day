package engine

// WFTDA 1.1 Additional Jams: the period clock must show less than 30 seconds; the rule fixes this number, so it is not a ruleset field.
const additionalJamPeriodRemainingLimitMs = 30_000

// StartAdditionalJam records the Head Referee's decision to run another jam at the end of the game (WFTDA 1.1). It stays in the last period and takes its form from the jam that ended; the minimum lineup gap does not apply because waiting it out would expire the period.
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
	if g.state.Period != g.rules.Periods || g.state.InOvertime || g.state.InjuryContinuationUpcoming {
		return ErrInvalidTransition
	}
	ended := g.jamScores[g.currentJamID()]
	remainingMs := g.state.PeriodClock.ComputeDisplayMs(serverNowMs)
	switch g.state.Phase {
	case PhaseRegulationEnded:
	case PhaseLineup:
		// Period expiry is realized lazily; once the clock hits 0:00 during lineup the game is at regulation end.
		if remainingMs != 0 {
			return ErrInvalidTransition
		}
	default:
		return ErrInvalidTransition
	}
	if ended == nil || remainingMs >= additionalJamPeriodRemainingLimitMs || (ended.overtime && remainingMs != 0) {
		return ErrInvalidTransition
	}
	snapshot := g.captureUndo(TransitionStartAdditionalJam)
	if g.state.Phase == PhaseLineup && remainingMs == 0 {
		g.closePeriodAtExpiry()
	}
	state := g.state
	if ended.overtime {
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
	var lateStart bool
	if state.Phase == PhaseRegulationEnded && remainingMs > 0 {
		state.PeriodClock = state.PeriodClock.StartAt(serverNowMs)
	}
	g.commitJam(serverNowMs, state, g.nextJamDurationMs(&state), lateStart, nil, snapshot)
	return nil
}
