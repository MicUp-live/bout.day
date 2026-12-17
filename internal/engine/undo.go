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
	TransitionSetSuddenScoring      Transition = "set_sudden_scoring"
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
	// JamLine delta from CRG Team.restoreSnapshot: clock undo never rewinds scorekeeper entries (Lead, Lost, Calloff, Injury).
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
	g.rewindUndoneBoxTrips(saved, deletedJams)
	checkAtMs := g.boxTimeLimitMs(serverNowMs)
	jamActive := g.jamActiveAt(serverNowMs)
	g.restoreBoxServedAnchors(saved, checkAtMs)
	g.requeueOverflowBlockers(saved, checkAtMs, jamActive)
	g.finalizeUndoneBoxTrips(serverNowMs, stoppedAtMs, deletedJams)
	g.promoteQueuedBlockers(Home, checkAtMs, jamActive)
	g.promoteQueuedBlockers(Away, checkAtMs, jamActive)
}

func (g *Game) rewindUndoneBoxTrips(saved []BoxTrip, deletedJams map[JamID]bool) {
	// Newest first, so when two trips for one skater could reopen, the newer sit is the one left open.
	for i := len(g.boxTrips) - 1; i >= 0; i-- {
		trip := &g.boxTrips[i]
		if trip.Ended && trip.endedBySwap && deletedJams[trip.EndedInJam] {
			trip.endedBySwap = false
			g.reopenTripIfUnique(trip)
		}
		g.restoreTripShortening(trip, i, saved, deletedJams)
		if !trip.Ended || !trip.EndedAtExpiry || (i < len(saved) && saved[i].Ended) {
			continue
		}
		trip.EndedAtExpiry = false
		// JamLine delta: CRG ties a trip to one fielding, so it never has a second open trip to collide with. Here the newer sit stays open and this trip stays closed with its rewound time.
		g.reopenTripIfUnique(trip)
	}
}

func (g *Game) reopenTripIfUnique(trip *BoxTrip) {
	if !g.skaterHasOpenTrip(trip.Team, trip.SkaterID, trip.ID) && !g.skaterHasOpenTrip(trip.Team, trip.SubstitutedBy, trip.ID) {
		trip.Ended, trip.EndedInJam, trip.EndedBetweenJams = false, JamID{}, false
	}
}

func (g *Game) restoreTripShortening(trip *BoxTrip, idx int, saved []BoxTrip, deletedJams map[JamID]bool) {
	if idx >= len(saved) {
		if trip.shortened && deletedJams[trip.StartedInJam] {
			// Reverse automatic two-jammer shortening applied in an undone jam.
			trip.shortened = false
			trip.ShortenedToMs = 0
			trip.waivedMs = 0
			trip.extraWaivedMs = 0
			trip.DurationMs = int64(trip.Penalties) * g.rules.PenaltyDurationMs
		}
		return
	}
	s := saved[idx]
	if s.Ended || (trip.shortened == s.shortened && trip.ShortenedToMs == s.ShortenedToMs && trip.waivedMs == s.waivedMs && trip.extraWaivedMs == s.extraWaivedMs) {
		return
	}
	// Reverse automatic two-jammer shortening applied in an undone jam while keeping any tracker penalty edits.
	trip.shortened = s.shortened
	trip.ShortenedToMs = s.ShortenedToMs
	trip.waivedMs = s.waivedMs
	trip.extraWaivedMs = min(s.extraWaivedMs, int64(trip.Penalties-1)*g.rules.PenaltyDurationMs)
	trip.DurationMs = max(0, int64(trip.Penalties)*g.rules.PenaltyDurationMs-trip.waivedMs-trip.extraWaivedMs)
}

func (g *Game) restoreBoxServedAnchors(saved []BoxTrip, checkAtMs int64) {
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if i < len(saved) {
			trip.Served = saved[i].Served
		} else {
			// Mirrors CRG BoxTripImpl.restoreSnapshot resetting a trip seated during reverted time.
			trip.Served = ClockAnchor{}
		}
		if trip.Standing && !trip.standingOverride && !trip.Ended && !trip.InQueue {
			trip.standingViolation = trip.RemainingMs(checkAtMs) > g.rules.PenaltyStandingCueMs
			trip.TimingStopped = trip.manualStop || trip.standingViolation
		}
	}
}

func (g *Game) isOverflowBlockerSeat(trip *BoxTrip, checkAtMs int64) bool {
	if trip.forcedSeat || trip.Ended || trip.InQueue || trip.Role == RoleJammer {
		return false
	}
	seats := 0
	for _, other := range g.boxTrips {
		if !other.forcedSeat && other.ID != trip.ID && other.Team == trip.Team && other.Role != RoleJammer && !other.Ended && !other.InQueue &&
			(!other.Standing || other.RemainingMs(checkAtMs) > g.rules.PenaltyStandingCueMs) {
			seats++
		}
	}
	return seats >= 2
}

func (g *Game) requeueOverflowBlockers(saved []BoxTrip, checkAtMs int64, jamActive bool) {
	// Queue overflow Blockers created during the undone transition first so prior seated Blockers keep their seats.
	for i := len(saved); i < len(g.boxTrips); i++ {
		trip := &g.boxTrips[i]
		if g.isOverflowBlockerSeat(trip, checkAtMs) {
			queueRewoundTrip(trip, checkAtMs, trip.RemovedFromPlay && jamActive)
		}
	}
	for i := range saved {
		trip := &g.boxTrips[i]
		if saved[i].InQueue && g.isOverflowBlockerSeat(trip, checkAtMs) {
			queueRewoundTrip(trip, checkAtMs, saved[i].StandingBesideBox)
		}
	}
	// Enforce the 2-Blocker seat cap even when a standing trip's seat was taken and reclaimed during the undone transition.
	for i := len(g.boxTrips) - 1; i >= 0; i-- {
		trip := &g.boxTrips[i]
		if trip.Standing && trip.RemainingMs(checkAtMs) <= g.rules.PenaltyStandingCueMs {
			continue
		}
		if g.isOverflowBlockerSeat(trip, checkAtMs) {
			queueRewoundTrip(trip, checkAtMs, trip.RemovedFromPlay && jamActive)
		}
	}
}

func queueRewoundTrip(trip *BoxTrip, checkAtMs int64, standingBeside bool) {
	trip.InQueue = true
	trip.Standing = false
	trip.standingViolation = false
	trip.TimingStopped = trip.manualStop
	trip.StandingBesideBox = standingBeside
	trip.Served = trip.Served.StopAt(checkAtMs)
}

func (g *Game) finalizeUndoneBoxTrips(serverNowMs, stoppedAtMs int64, deletedJams map[JamID]bool) {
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
}
