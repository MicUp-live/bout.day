package engine

import (
	"errors"
	"slices"
)

var ErrNothingToUndo = errors.New("no clock transition is available to undo")

type Transition string

const (
	TransitionStartJam              Transition = "start_jam"
	TransitionEndJam                Transition = "end_jam"
	TransitionEndPeriod             Transition = "end_period"
	TransitionStartTimeout          Transition = "start_timeout"
	TransitionEndTimeout            Transition = "end_timeout"
	TransitionStartOvertime         Transition = "start_overtime"
	TransitionStartAdditionalJam    Transition = "start_additional_jam"
	TransitionRetainOfficialReview  Transition = "retain_official_review"
	TransitionSetPeriodClock        Transition = "set_period_clock"
	TransitionSetNextJamClock       Transition = "set_next_jam_clock"
	TransitionSetInjuryContinuation Transition = "set_injury_continuation"
	TransitionRecordSkaterInjury    Transition = "record_skater_injury"
)

const clockUndoDepth = 5

type undoSnapshot struct {
	transition                Transition
	state                     GameState
	lastJamEndedAtMs          int64
	timeoutEndedAtMs          int64
	overtimeLineupStartedAtMs int64
	shortPeriodAtJamEnd       bool
	periodEndDeclined         bool
	periodStatus              periodStatus
	lineupElapsedMs           int64
	previousJamID             JamID
	jamCount                  int
	boxTrips                  []BoxTrip
	rosters                   [2][]Skater
	unrostered                [2]map[string]unrosteredStatus
}

type clockUndo struct {
	ring [clockUndoDepth]undoSnapshot
	head int
	size int
}

func (u *clockUndo) push(snapshot undoSnapshot) {
	u.head = (u.head + 1) % clockUndoDepth
	u.ring[u.head] = snapshot
	u.size = min(u.size+1, clockUndoDepth)
}

func (u *clockUndo) pop() (undoSnapshot, bool) {
	if u.size == 0 {
		return undoSnapshot{}, false
	}
	snapshot := u.ring[u.head]
	u.ring[u.head] = undoSnapshot{}
	u.head = (u.head + clockUndoDepth - 1) % clockUndoDepth
	u.size--
	return snapshot, true
}

func (g *Game) captureUndo(transition Transition) undoSnapshot {
	return undoSnapshot{
		transition:                transition,
		state:                     g.state,
		lastJamEndedAtMs:          g.lastJamEndedAtMs,
		timeoutEndedAtMs:          g.timeoutEndedAtMs,
		overtimeLineupStartedAtMs: g.overtimeLineupStartedAtMs,
		shortPeriodAtJamEnd:       g.shortPeriodAtJamEnd,
		periodEndDeclined:         g.periodEndDeclined,
		periodStatus:              g.periodStatus,
		lineupElapsedMs:           g.lineupElapsedMs,
		previousJamID:             g.previousJamID,
		jamCount:                  len(g.jamOrder),
		boxTrips:                  cloneBoxTrips(g.boxTrips),
		rosters:                   [2][]Skater{slices.Clone(g.rosters[0]), slices.Clone(g.rosters[1])},
		unrostered:                cloneUnrostered(g.unrostered),
	}
}

func (g *Game) UndoableTransitions() []Transition {
	transitions := make([]Transition, 0, g.undo.size)
	for i := range g.undo.size {
		transitions = append(transitions, g.undo.ring[(g.undo.head+clockUndoDepth-i)%clockUndoDepth].transition)
	}
	return transitions
}

// Restored anchors keep their original start times, so clocks that were running read as if the transition never happened.
func (g *Game) ClockUndo(serverNowMs int64) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	snapshot, ok := g.undo.pop()
	if !ok {
		return ErrNothingToUndo
	}
	g.settleBoxTrips(g.boxTimeLimitMs(serverNowMs))
	undoneJamEndMs := g.lastJamEndedAtMs
	g.state = snapshot.state
	g.lastJamEndedAtMs = snapshot.lastJamEndedAtMs
	g.timeoutEndedAtMs = snapshot.timeoutEndedAtMs
	g.overtimeLineupStartedAtMs = snapshot.overtimeLineupStartedAtMs
	g.shortPeriodAtJamEnd = snapshot.shortPeriodAtJamEnd
	g.periodEndDeclined = snapshot.periodEndDeclined
	g.periodStatus = snapshot.periodStatus
	g.lineupElapsedMs = snapshot.lineupElapsedMs
	g.previousJamID = snapshot.previousJamID
	g.restoreInjurySnapshots(snapshot.rosters, snapshot.unrostered)
	deletedJams := make(map[JamID]bool)
	for _, jam := range g.jamOrder[snapshot.jamCount:] {
		for i, team := range g.jamScores[jam].teams {
			for _, trip := range team.Trips {
				g.teamPoints[i] -= trip.BeforeStarPass + trip.AfterStarPass
			}
		}
		delete(g.jamScores, jam)
		deletedJams[jam] = true
	}
	g.jamOrder = g.jamOrder[:snapshot.jamCount]
	if jam := g.jamScores[g.currentJamID()]; snapshot.transition == TransitionEndJam && jam != nil {
		// Mirrors CRG Team.restoreSnapshot clearing jam-end flags once the jam runs again. JamLine delta: CRG also restores Lead and Lost, but clock undo here never rewinds scorekeeper entries.
		for i := range jam.teams {
			jam.teams[i].Calloff, jam.teams[i].Injury = false, false
		}
	}
	stoppedAtMs := serverNowMs
	if snapshot.transition == TransitionEndJam {
		stoppedAtMs = undoneJamEndMs
	}
	g.restoreBoxTimers(serverNowMs, stoppedAtMs, snapshot.boxTrips, deletedJams)
	g.settleBoxTrips(g.boxTimeLimitMs(serverNowMs))
	g.lastCommandMs = serverNowMs
	return nil
}

// Undo rewinds only box time served during the undone transition; seats, penalties, Time Stopped, and tracker ends belong to the penalty box tracker and stay.
func (g *Game) restoreBoxTimers(serverNowMs, stoppedAtMs int64, saved []BoxTrip, deletedJams map[JamID]bool) {
	// Newest first, so when two trips for one skater could reopen, the newer sit is the one left open.
	for i := len(g.boxTrips) - 1; i >= 0; i-- {
		trip := &g.boxTrips[i]
		if trip.Ended && trip.endedBySwap && deletedJams[trip.EndedInJam] {
			trip.endedBySwap = false
			if !g.skaterHasOpenTrip(trip.Team, trip.SkaterID, trip.ID) && !g.skaterHasOpenTrip(trip.Team, trip.SubstitutedBy, trip.ID) {
				trip.Ended, trip.EndedInJam, trip.EndedBetweenJams = false, JamID{}, false
			}
		}
		if i >= len(saved) {
			if trip.shortened && deletedJams[trip.StartedInJam] {
				// Reverse automatic two-jammer shortening applied in an undone jam.
				trip.shortened = false
				trip.ShortenedToMs = 0
				trip.waivedMs = 0
				trip.extraWaivedMs = 0
				trip.DurationMs = int64(trip.Penalties) * g.rules.PenaltyDurationMs
			}
		} else if !saved[i].Ended && (trip.shortened != saved[i].shortened || trip.ShortenedToMs != saved[i].ShortenedToMs || trip.waivedMs != saved[i].waivedMs || trip.extraWaivedMs != saved[i].extraWaivedMs) {
			// Reverse automatic two-jammer shortening applied in an undone jam while keeping any tracker penalty edits.
			trip.shortened = saved[i].shortened
			trip.ShortenedToMs = saved[i].ShortenedToMs
			trip.waivedMs = saved[i].waivedMs
			trip.extraWaivedMs = saved[i].extraWaivedMs
			maxExtra := int64(trip.Penalties-1) * g.rules.PenaltyDurationMs
			if trip.extraWaivedMs > maxExtra {
				trip.extraWaivedMs = maxExtra
			}
			trip.DurationMs = max(0, int64(trip.Penalties)*g.rules.PenaltyDurationMs-trip.waivedMs-trip.extraWaivedMs)
		}
		if !trip.Ended || !trip.EndedAtExpiry || (i < len(saved) && saved[i].Ended) {
			continue
		}
		trip.EndedAtExpiry = false
		// JamLine delta: CRG ties a trip to one fielding, so it never has a second open trip to collide with. Here the newer sit stays open and this trip stays closed with its rewound time.
		if !g.skaterHasOpenTrip(trip.Team, trip.SkaterID, trip.ID) && !g.skaterHasOpenTrip(trip.Team, trip.SubstitutedBy, trip.ID) {
			trip.Ended, trip.EndedInJam, trip.EndedBetweenJams = false, JamID{}, false
		}
	}
	checkAtMs := g.boxTimeLimitMs(serverNowMs)
	jamActive := g.jamActiveAt(serverNowMs)
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if i < len(saved) {
			trip.Served = saved[i].Served
		} else {
			// Mirrors CRG BoxTripImpl.restoreSnapshot resetting a trip seated during reverted time.
			trip.Served = ClockAnchor{}
		}
		if trip.Standing && !trip.Ended && !trip.InQueue {
			trip.standingViolation = trip.RemainingMs(checkAtMs) > standingCueWindowMs
			trip.TimingStopped = trip.manualStop || trip.standingViolation
		}
	}
	// Queue overflow Blockers created during the undone transition first so prior seated Blockers keep their seats.
	for i := len(saved); i < len(g.boxTrips); i++ {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.InQueue || trip.Role == RoleJammer {
			continue
		}
		if g.occupiedBlockerSeatsExcluding(g.boxTrips, trip.Team, checkAtMs, trip.ID) >= 2 {
			trip.InQueue = true
			trip.Standing = false
			trip.standingViolation = false
			trip.TimingStopped = trip.manualStop
			trip.StandingBesideBox = trip.RemovedFromPlay && jamActive
			trip.Served = trip.Served.StopAt(checkAtMs)
		}
	}
	for i := range saved {
		trip := &g.boxTrips[i]
		if !trip.Ended && saved[i].InQueue && !trip.InQueue && trip.Role != RoleJammer && g.occupiedBlockerSeatsExcluding(g.boxTrips, trip.Team, checkAtMs, trip.ID) >= 2 {
			trip.InQueue = true
			trip.Standing = false
			trip.standingViolation = false
			trip.TimingStopped = trip.manualStop
			trip.StandingBesideBox = saved[i].StandingBesideBox
			trip.Served = trip.Served.StopAt(checkAtMs)
		}
	}
	// Enforce the 2-Blocker seat cap even when a standing trip's seat was taken and reclaimed during the undone transition.
	for i := len(g.boxTrips) - 1; i >= 0; i-- {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.InQueue || trip.Role == RoleJammer {
			continue
		}
		if trip.Standing && trip.RemainingMs(checkAtMs) <= standingCueWindowMs {
			continue
		}
		if g.occupiedBlockerSeatsExcluding(g.boxTrips, trip.Team, checkAtMs, trip.ID) >= 2 {
			trip.InQueue = true
			trip.Standing = false
			trip.standingViolation = false
			trip.TimingStopped = trip.manualStop
			trip.StandingBesideBox = trip.RemovedFromPlay && jamActive
			trip.Served = trip.Served.StopAt(checkAtMs)
		}
	}
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if deletedJams[trip.StartedInJam] {
			trip.StartedInJam, trip.StartedBetweenJams = g.currentJamID(), g.state.Phase != PhaseJam
		}
		if trip.Ended && deletedJams[trip.EndedInJam] {
			trip.EndedInJam, trip.EndedBetweenJams = g.currentJamID(), g.state.Phase != PhaseJam
		}
		if g.state.Phase == PhaseJam && !trip.Ended && !trip.TimingStopped && !trip.InQueue {
			trip.Served = trip.Served.StartAt(serverNowMs)
			continue
		}
		// A snapshot clock that was running stops where the undone jam end stopped it, never counting lineup time or time past the trip's end.
		stopMs := min(stoppedAtMs, serverNowMs)
		if expiryMs, ok := (BoxTrip{DurationMs: trip.DurationMs, Served: trip.Served}).expiryMs(); ok {
			stopMs = min(stopMs, expiryMs)
		}
		trip.Served = trip.Served.StopAt(stopMs)
	}
	g.promoteQueuedBlockers(Home, checkAtMs, jamActive)
	g.promoteQueuedBlockers(Away, checkAtMs, jamActive)
}
