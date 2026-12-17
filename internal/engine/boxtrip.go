package engine

import (
	"errors"
	"math"
	"slices"
)

var (
	ErrUnknownBoxTrip      = errors.New("box trip does not exist")
	ErrBoxTripEnded        = errors.New("box trip has already ended")
	ErrInvalidPenaltyCount = errors.New("a box trip serves at least one penalty")
	ErrSkaterAlreadyInBox  = errors.New("skater already has an open box trip")
)

type BoxTripID int

// Served runs only while a jam does. The engine never ticks, so a trip whose time ran out mid-jam is realized at its expiry instant by the next command or read.
type BoxTrip struct {
	ID                 BoxTripID
	Team               TeamSide
	SkaterID           string
	Role               SkaterRole
	Penalties          int
	PenaltyCodes       []string
	DurationMs         int64
	ShortenedToMs      int64
	Served             ClockAnchor
	TimingStopped      bool
	InQueue            bool
	Standing           bool
	RemovedFromPlay    bool
	StandingBesideBox  bool
	SubstitutedBy      string
	Ended              bool
	StartedInJam       JamID
	StartedBetweenJams bool
	EndedInJam         JamID
	EndedBetweenJams   bool
	// EndedAtExpiry marks an end caused by jam time running out, which clock undo may reverse; tracker ends are never reversed by undo.
	EndedAtExpiry bool

	manualStop        bool
	standingViolation bool
	standingOverride  bool
	forcedSeat        bool
	shortened         bool
	waivedMs          int64
	extraWaivedMs     int64
	endedBySwap       bool
}

func activeBoxSkater(trip BoxTrip) string {
	if trip.SubstitutedBy != "" {
		return trip.SubstitutedBy
	}
	return trip.SkaterID
}

func (b BoxTrip) StandingViolation() bool {
	return b.standingViolation
}

func (b BoxTrip) RemainingMs(serverNowMs int64) int64 {
	return max(0, b.DurationMs-b.Served.ComputeDisplayMs(serverNowMs))
}

func (b BoxTrip) expiryMs() (int64, bool) {
	if b.Ended || !b.Served.Running {
		return 0, false
	}
	rem := max(0, b.DurationMs-b.Served.BaseMs)
	if b.Served.StartedAtServerMs > math.MaxInt64-rem {
		return 0, false
	}
	return b.Served.StartedAtServerMs + rem, true
}

func (g *Game) StartBoxTrip(serverNowMs int64, team TeamSide, skaterID string, penalties int) (BoxTripID, error) {
	return g.StartBoxTripWithRole(serverNowMs, team, skaterID, penalties, "")
}

func (g *Game) StartBoxTripWithRole(serverNowMs int64, team TeamSide, skaterID string, penalties int, roleOverride SkaterRole) (BoxTripID, error) {
	if err := g.validateStartBoxTrip(serverNowMs, team, penalties); err != nil {
		return 0, err
	}
	limitMs := g.boxTimeLimitMs(serverNowMs)
	jamActive := g.jamActiveAt(serverNowMs)
	g.settleBoxTrips(limitMs)
	if g.skaterHasOpenTrip(team, skaterID, 0) {
		return 0, ErrSkaterAlreadyInBox
	}

	role := g.boxRoleForSkater(team, skaterID)
	if roleOverride == RoleJammer || roleOverride == RoleBlocker {
		role = roleOverride
	}
	codes, linkedIdx, forceBlocker := g.linkPendingPenalties(team, skaterID, penalties, jamActive)
	if forceBlocker {
		role = RoleBlocker
	}

	trip := BoxTrip{
		ID:                 BoxTripID(len(g.boxTrips) + 1),
		Team:               team,
		SkaterID:           skaterID,
		Role:               role,
		Penalties:          penalties,
		PenaltyCodes:       codes,
		DurationMs:         int64(penalties) * g.rules.PenaltyDurationMs,
		StartedInJam:       g.currentJamID(),
		StartedBetweenJams: !jamActive,
		RemovedFromPlay:    g.isRemovedFromPlay(team, skaterID),
	}

	if g.placeNewBoxTrip(&trip, limitMs, jamActive) {
		g.state.NoOpposingJammer = true
	}
	g.boxTrips = append(g.boxTrips, trip)
	for _, idx := range linkedIdx {
		g.penalties[team-Home][idx].BoxTripID = trip.ID
	}
	g.lastCommandMs = serverNowMs
	return trip.ID, nil
}

func (g *Game) validateStartBoxTrip(serverNowMs int64, team TeamSide, penalties int) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if penalties < 1 || int64(penalties) > math.MaxInt64/g.rules.PenaltyDurationMs {
		return ErrInvalidPenaltyCount
	}
	return nil
}

func (g *Game) linkPendingPenalties(team TeamSide, skaterID string, penalties int, jamActive bool) (codes []string, linkedIdx []int, forceBlocker bool) {
	if skaterID == "" {
		return nil, nil, false
	}
	hasCaptainServed := false
	hasNonCaptainServed := false
	for i := range g.penalties[team-Home] {
		p := &g.penalties[team-Home][i]
		if p.SkaterID != skaterID || p.BoxTripID != 0 || len(codes) >= penalties {
			continue
		}
		codes = append(codes, p.Code)
		linkedIdx = append(linkedIdx, i)
		if p.CaptainServed {
			hasCaptainServed = true
		} else {
			hasNonCaptainServed = true
		}
	}
	return codes, linkedIdx, hasCaptainServed && (!jamActive || !hasNonCaptainServed)
}

func (g *Game) placeNewBoxTrip(trip *BoxTrip, limitMs int64, jamActive bool) bool {
	if trip.Role == RoleJammer {
		return g.placeJammerBoxTrip(trip, limitMs, jamActive)
	}
	g.placeBlockerBoxTrip(trip, limitMs, jamActive)
	return false
}

func (g *Game) placeJammerBoxTrip(trip *BoxTrip, limitMs int64, jamActive bool) bool {
	other := TeamSide(otherTeamIndex(trip.Team)) + Home
	oppTrip := g.openJammerBoxTrip(other)
	if oppTrip != nil {
		if jamActive {
			g.applyJammerSwap(trip, oppTrip, limitMs, g.currentJamID(), jamActive, true)
		}
		return false
	}
	if !jamActive {
		return false
	}
	trip.Served = trip.Served.StartAt(limitMs)
	return !g.hasActiveOpposingJammer(g.currentJamID(), trip.Team)
}

func (g *Game) placeBlockerBoxTrip(trip *BoxTrip, limitMs int64, jamActive bool) {
	if g.occupiedBlockerSeats(trip.Team, limitMs) >= 2 || (!trip.RemovedFromPlay && g.isSoleActiveBlockerOnSlice(g.boxTrips, g.currentJamID(), trip.Team, trip.SkaterID, jamActive)) {
		trip.InQueue = true
		if trip.RemovedFromPlay && jamActive {
			// WFTDA 2025 §4.5: mid-Jam removed In-Queue skater stands beside the Box rather than returning to track.
			trip.StandingBesideBox = true
		}
		return
	}
	if jamActive {
		trip.Served = trip.Served.StartAt(limitMs)
	}
}

func (g *Game) AddBoxTripPenalty(serverNowMs int64, id BoxTripID) error {
	return g.changeBoxTripPenalties(serverNowMs, id, 1)
}

func (g *Game) RemoveBoxTripPenalty(serverNowMs int64, id BoxTripID) error {
	return g.changeBoxTripPenalties(serverNowMs, id, -1)
}

func (g *Game) changeBoxTripPenalties(serverNowMs int64, id BoxTripID, delta int) error {
	limitMs := g.boxTimeLimitMs(serverNowMs)
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err == ErrBoxTripEnded && delta > 0 && g.boxTrips[id-1].EndedAtExpiry {
		trip = &g.boxTrips[id-1]
		if g.skaterHasOpenTrip(trip.Team, activeBoxSkater(*trip), id) {
			return ErrSkaterAlreadyInBox
		}
	} else if err != nil {
		return err
	}
	if (delta > 0 && trip.Penalties > math.MaxInt-delta) || trip.Penalties+delta < 1 {
		return ErrInvalidPenaltyCount
	}
	newPenalties := trip.Penalties + delta
	if int64(newPenalties) > math.MaxInt64/g.rules.PenaltyDurationMs {
		return ErrInvalidPenaltyCount
	}
	if delta < 0 {
		maxExtra := int64(newPenalties-1) * g.rules.PenaltyDurationMs
		if trip.extraWaivedMs > maxExtra {
			trip.extraWaivedMs = maxExtra
		}
	}
	trip.Penalties = newPenalties
	trip.DurationMs = max(0, int64(newPenalties)*g.rules.PenaltyDurationMs-trip.waivedMs-trip.extraWaivedMs)
	if delta < 0 && len(trip.PenaltyCodes) > newPenalties {
		g.trimExcessBoxTripPenalties(trip, newPenalties)
	}
	jamActive := g.jamActiveAt(serverNowMs)
	if trip.EndedAtExpiry {
		// Unlike CRG unend, don't charge time after Done while the skater was released.
		trip.Ended, trip.EndedAtExpiry, trip.EndedInJam = false, false, JamID{}
		trip.Standing = false
		if trip.Role != RoleJammer && !trip.forcedSeat && g.occupiedBlockerSeatsExcluding(g.boxTrips, trip.Team, limitMs, id) >= 2 {
			trip.InQueue = true
			trip.StandingBesideBox = trip.RemovedFromPlay && jamActive
		} else if jamActive {
			trip.Served = trip.Served.StartAt(limitMs)
		}
	}
	if trip.Standing {
		g.updateStandingAfterPenaltyChange(trip, limitMs, jamActive)
	}
	g.finishPenaltyCountChange(trip, limitMs, jamActive)
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) trimExcessBoxTripPenalties(trip *BoxTrip, newPenalties int) {
	trip.PenaltyCodes = trip.PenaltyCodes[:newPenalties]
	kept := 0
	for i := range g.penalties[trip.Team-Home] {
		if g.penalties[trip.Team-Home][i].BoxTripID == trip.ID {
			if kept >= newPenalties {
				g.penalties[trip.Team-Home][i].BoxTripID = 0
			}
			kept++
		}
	}
}

func (g *Game) updateStandingAfterPenaltyChange(trip *BoxTrip, limitMs int64, jamActive bool) {
	trip.standingOverride = false
	rem := trip.RemainingMs(limitMs)
	if !trip.forcedSeat && rem > g.rules.PenaltyStandingCueMs && trip.Role != RoleJammer && g.occupiedBlockerSeatsExcluding(g.boxTrips, trip.Team, limitMs, trip.ID) >= 2 {
		// Seat was taken while standing in the standing cue window, so pushing remaining time past it queues the skater.
		trip.Standing = false
		trip.standingViolation = false
		trip.InQueue = true
		trip.TimingStopped = trip.manualStop
		trip.Served = trip.Served.StopAt(limitMs)
		trip.StandingBesideBox = trip.RemovedFromPlay && jamActive
		return
	}
	trip.standingViolation = rem > g.rules.PenaltyStandingCueMs
	trip.TimingStopped = trip.manualStop || trip.standingViolation
	if trip.TimingStopped {
		trip.Served = trip.Served.StopAt(limitMs)
	} else if jamActive && !trip.InQueue {
		trip.Served = trip.Served.StartAt(limitMs)
	}
}

func (g *Game) finishPenaltyCountChange(trip *BoxTrip, limitMs int64, jamActive bool) {
	if trip.RemainingMs(limitMs) == 0 {
		// Mirrors CRG BoxTripImpl ending a trip once its clock is at its end; the overserved time stays on the closed trip.
		g.endBoxTrip(trip, limitMs, g.currentJamID(), !jamActive)
		if trip.Role != RoleJammer {
			g.promoteQueuedBlockers(trip.Team, limitMs, jamActive)
		}
		return
	}
	if trip.Standing && !trip.standingViolation && trip.Role != RoleJammer {
		g.promoteQueuedBlockers(trip.Team, limitMs, jamActive)
	}
}

func (g *Game) SetBoxTripTimingStopped(serverNowMs int64, id BoxTripID, stopped bool) error {
	limitMs := g.boxTimeLimitMs(serverNowMs)
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	trip.manualStop = stopped
	if !stopped {
		trip.standingViolation = false
		trip.standingOverride = true
	}
	trip.TimingStopped = trip.manualStop || trip.standingViolation
	jamActive := g.jamActiveAt(serverNowMs)
	if trip.TimingStopped {
		trip.Served = trip.Served.StopAt(limitMs)
	} else if jamActive && !trip.InQueue {
		trip.Served = trip.Served.StartAt(limitMs)
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) SetBoxTripRole(at int64, id BoxTripID, role SkaterRole) error {
	if role != RoleJammer && role != RoleBlocker {
		return ErrInvalidTransition
	}
	trip, err := g.openBoxTrip(at, id)
	if err != nil {
		return err
	}
	// C4.4.1.A is a correction, not a second arrival triggering another swap.
	trip.Role = role
	if role == RoleJammer {
		trip.InQueue, trip.StandingBesideBox = false, false
		if g.jamActiveAt(at) && !trip.TimingStopped {
			trip.Served = trip.Served.StartAt(at)
		}
		g.promoteQueuedBlockers(trip.Team, g.boxTimeLimitMs(at), g.jamActiveAt(at))
	} else if !trip.InQueue {
		trip.forcedSeat = true
	}
	g.lastCommandMs = at
	return nil
}

func (g *Game) ForceSeatBoxTrip(at int64, id BoxTripID) error {
	trip, err := g.openBoxTrip(at, id)
	if err != nil {
		return err
	}
	if !trip.InQueue {
		return ErrInvalidTransition
	}
	trip.InQueue, trip.StandingBesideBox, trip.forcedSeat = false, false, true
	return g.SetBoxTripTimingStopped(at, id, false)
}

func (g *Game) SetBoxTripStanding(serverNowMs int64, id BoxTripID, standing bool) error {
	limitMs := g.boxTimeLimitMs(serverNowMs)
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	if trip.InQueue {
		g.lastCommandMs = serverNowMs
		return nil
	}
	rem := trip.RemainingMs(limitMs)
	trip.Standing = standing
	trip.standingOverride = false
	trip.standingViolation = !trip.InQueue && ((standing && rem > g.rules.PenaltyStandingCueMs) || (!standing && rem <= g.rules.PenaltyStandingCueMs))
	trip.TimingStopped = trip.manualStop || trip.standingViolation
	jamActive := g.jamActiveAt(serverNowMs)
	if trip.TimingStopped {
		trip.Served = trip.Served.StopAt(limitMs)
	} else if jamActive && !trip.InQueue {
		trip.Served = trip.Served.StartAt(limitMs)
	}
	if standing && !trip.standingViolation && !trip.InQueue && trip.Role != RoleJammer {
		// WFTDA 4.4.1: a Blocker standing for the final 10s (the standing cue) opens their seat for a queued Blocker.
		g.promoteQueuedBlockers(trip.Team, limitMs, jamActive)
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) SubstituteBoxTrip(serverNowMs int64, id BoxTripID, subSkaterID string) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if subSkaterID == "" {
		return ErrUnknownSkater
	}
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	if g.skaterHasOpenTrip(trip.Team, subSkaterID, id) {
		return ErrSkaterAlreadyInBox
	}
	if subSkaterID != trip.SkaterID {
		trip.SubstitutedBy = subSkaterID
	} else {
		trip.SubstitutedBy = ""
	}
	trip.RemovedFromPlay = false
	trip.StandingBesideBox = false
	g.lastCommandMs = serverNowMs
	return nil
}

// EndBoxTrip is the tracker's early release, such as both jammers seated (WFTDA 4.4); time running out ends a trip on its own.
func (g *Game) EndBoxTrip(serverNowMs int64, id BoxTripID) error {
	limitMs := g.boxTimeLimitMs(serverNowMs)
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	jamActive := g.jamActiveAt(serverNowMs)
	g.endBoxTrip(trip, limitMs, g.currentJamID(), !jamActive)
	if trip.Role != RoleJammer {
		g.promoteQueuedBlockers(trip.Team, limitMs, jamActive)
	}
	g.lastCommandMs = serverNowMs
	return nil
}

// Reads take the time so a trip whose time ran out since the last command reads as ended at its expiry, not as a clock still running past zero.
func (g *Game) BoxTrip(serverNowMs int64, id BoxTripID) (BoxTrip, bool) {
	if id < 1 || int(id) > len(g.boxTrips) {
		return BoxTrip{}, false
	}
	trips := g.BoxTrips(serverNowMs)
	return trips[id-1], true
}

func (g *Game) BoxTrips(serverNowMs int64) []BoxTrip {
	trips := cloneBoxTrips(g.boxTrips)
	limitMs := g.boxTimeLimitMs(serverNowMs)
	g.settleBoxTripsOnSlice(trips, limitMs)
	for i := range trips {
		if limitMs < serverNowMs && !trips[i].Ended && trips[i].Served.Running {
			trips[i].Served = trips[i].Served.StopAt(limitMs)
		}
	}
	return trips
}

func cloneBoxTrips(src []BoxTrip) []BoxTrip {
	if src == nil {
		return nil
	}
	out := make([]BoxTrip, len(src))
	for i, trip := range src {
		trip.PenaltyCodes = slices.Clone(trip.PenaltyCodes)
		out[i] = trip
	}
	return out
}

func (g *Game) openBoxTrip(serverNowMs int64, id BoxTripID) (*BoxTrip, error) {
	if serverNowMs < g.lastCommandMs {
		return nil, ErrStaleTransition
	}
	if id < 1 || int(id) > len(g.boxTrips) {
		return nil, ErrUnknownBoxTrip
	}
	g.settleBoxTrips(g.boxTimeLimitMs(serverNowMs))
	trip := &g.boxTrips[id-1]
	if trip.Ended {
		return nil, ErrBoxTripEnded
	}
	return trip, nil
}

// An empty skaterID is a placeholder for an unidentified skater seated before jersey entry; multiple placeholders must not collide.
func (g *Game) skaterHasOpenTrip(team TeamSide, skaterID string, except BoxTripID) bool {
	if skaterID == "" {
		return false
	}
	for _, trip := range g.boxTrips {
		if trip.ID != except && !trip.Ended && trip.Team == team && activeBoxSkater(trip) == skaterID {
			return true
		}
	}
	return false
}

func (g *Game) endBoxTrip(trip *BoxTrip, serverNowMs int64, jam JamID, betweenJams bool) {
	trip.Served = trip.Served.StopAt(serverNowMs)
	trip.Ended = true
	trip.EndedInJam = jam
	trip.EndedBetweenJams = betweenJams
	trip.EndedAtExpiry = false
	trip.endedBySwap = false
}

func (g *Game) jamActiveAt(serverNowMs int64) bool {
	return g.state.Phase == PhaseJam && g.state.JamClock.ComputeDisplayMs(serverNowMs) > 0
}

// A jam left running past its own clock does not serve box time beyond the jam clock's expiry, matching where EndJam stops the box.
func (g *Game) boxTimeLimitMs(serverNowMs int64) int64 {
	jam := g.state.JamClock
	if g.state.Phase == PhaseJam && jam.Running && jam.ComputeDisplayMs(serverNowMs) == 0 {
		return min(serverNowMs, jam.StartedAtServerMs+jam.BaseMs)
	}
	return serverNowMs
}

func (g *Game) settleBoxTrips(limitMs int64) {
	g.settleBoxTripsOnSlice(g.boxTrips, limitMs)
}

func (g *Game) settleBoxTripsOnSlice(trips []BoxTrip, limitMs int64) {
	if g.state.Phase != PhaseJam {
		return
	}
	for {
		earliestIdx, earliestMs := g.nextBoxTransition(trips, limitMs)
		if earliestIdx == -1 {
			return
		}
		trip := &trips[earliestIdx]
		if trip.RemainingMs(earliestMs) > 0 {
			// A manually resumed standing blocker frees the seat at the cue, not at the next read.
			trip.Served = trip.Served.StopAt(earliestMs).StartAt(earliestMs)
			g.promoteQueuedBlockersOnSlice(trips, trip.Team, earliestMs, true)
			continue
		}
		g.endBoxTrip(trip, earliestMs, g.currentJamID(), false)
		trip.EndedAtExpiry = true
		if trip.Role != RoleJammer {
			g.promoteQueuedBlockersOnSlice(trips, trip.Team, earliestMs, true)
		}
	}
}

func (g *Game) nextBoxTransition(trips []BoxTrip, limitMs int64) (int, int64) {
	earliestIdx := -1
	var earliestMs int64
	for i := range trips {
		b := trips[i]
		exp, ok := b.expiryMs()
		if ok && b.Standing && b.Role != RoleJammer && b.DurationMs-b.Served.BaseMs > g.rules.PenaltyStandingCueMs {
			exp -= g.rules.PenaltyStandingCueMs
		}
		if !ok || exp > limitMs {
			continue
		}
		if earliestIdx == -1 || exp < earliestMs {
			earliestIdx = i
			earliestMs = exp
		}
	}
	return earliestIdx, earliestMs
}

func (g *Game) occupiedBlockerSeats(team TeamSide, atMs int64) int {
	return g.occupiedBlockerSeatsOnSlice(g.boxTrips, team, atMs)
}

func (g *Game) occupiedBlockerSeatsOnSlice(trips []BoxTrip, team TeamSide, atMs int64) int {
	return g.occupiedBlockerSeatsExcluding(trips, team, atMs, 0)
}

func (g *Game) occupiedBlockerSeatsExcluding(trips []BoxTrip, team TeamSide, atMs int64, except BoxTripID) int {
	seated := 0
	for _, trip := range trips {
		if trip.ID == except || trip.Ended || trip.Team != team || trip.Role == RoleJammer || trip.InQueue {
			continue
		}
		if trip.Standing && trip.RemainingMs(atMs) <= g.rules.PenaltyStandingCueMs {
			continue
		}
		seated++
	}
	return seated
}

func (g *Game) promoteQueuedBlockers(team TeamSide, atMs int64, jamActive bool) {
	g.promoteQueuedBlockersOnSlice(g.boxTrips, team, atMs, jamActive)
}

func (g *Game) promoteQueuedBlockersOnSlice(trips []BoxTrip, team TeamSide, atMs int64, jamActive bool) {
	for i := range trips {
		trip := &trips[i]
		if trip.Ended || trip.Team != team || trip.Role == RoleJammer || !trip.InQueue {
			continue
		}
		if g.occupiedBlockerSeatsOnSlice(trips, team, atMs) >= 2 {
			return
		}
		if !trip.RemovedFromPlay && g.isSoleActiveBlockerOnSlice(trips, g.currentJamID(), team, activeBoxSkater(*trip), jamActive) {
			continue
		}
		trip.InQueue = false
		trip.Standing = false
		trip.StandingBesideBox = false
		if jamActive && !trip.TimingStopped {
			trip.Served = trip.Served.StartAt(atMs)
		}
	}
}

func (g *Game) isSoleActiveBlockerOnSlice(trips []BoxTrip, jam JamID, team TeamSide, skaterID string, jamActive bool) bool {
	if !jamActive || skaterID == "" {
		return false
	}
	blockers := g.jamBlockers(jam, team)
	if !slices.Contains(blockers, skaterID) {
		return false
	}
	for _, b := range blockers {
		if b == skaterID {
			continue
		}
		if !hasOpenBoxTripOnSlice(trips, team, b) && !g.isIneligibleInJam(team, b, jam.Period) {
			return false
		}
	}
	return true
}

func (g *Game) jamBlockers(jam JamID, team TeamSide) []string {
	if g.lineups == nil {
		return nil
	}
	pair, ok := g.lineups[jam]
	if !ok {
		return nil
	}
	lineup := pair[team-Home]
	starPassed := false
	if js := g.jamScores[jam]; js != nil && js.teams[team-Home].StarPassTrip != 0 {
		starPassed = true
	}
	var blockers []string
	if starPassed {
		if lineup.JammerID != "" {
			blockers = append(blockers, lineup.JammerID)
		}
	} else if lineup.PivotID != "" {
		blockers = append(blockers, lineup.PivotID)
	}
	return append(blockers, lineup.BlockerIDs...)
}

func hasOpenBoxTripOnSlice(trips []BoxTrip, team TeamSide, skaterID string) bool {
	for _, trip := range trips {
		if !trip.Ended && trip.Team == team && activeBoxSkater(trip) == skaterID {
			return true
		}
	}
	return false
}

func (g *Game) openJammerBoxTrip(team TeamSide) *BoxTrip {
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if !trip.Ended && trip.Team == team && trip.Role == RoleJammer {
			return trip
		}
	}
	return nil
}

func (g *Game) applyJammerSwap(incoming, existing *BoxTrip, atMs int64, jam JamID, jamActive, markSwap bool) {
	p := g.rules.PenaltyDurationMs
	existingRem := existing.RemainingMs(atMs)
	if existingRem <= p {
		var served int64
		if existing.shortened && existing.DurationMs <= p {
			served = max(0, existing.DurationMs-existingRem)
		} else {
			served = max(0, p-existingRem)
		}
		g.endBoxTrip(existing, atMs, jam, false)
		existing.endedBySwap = markSwap
		incoming.shortened = true
		incoming.ShortenedToMs = served
		incoming.waivedMs = p - served
		incoming.extraWaivedMs = 0
		incoming.DurationMs = max(0, int64(incoming.Penalties)*p-incoming.waivedMs)
		if incoming.DurationMs == 0 {
			g.endBoxTrip(incoming, atMs, jam, false)
			incoming.endedBySwap = markSwap
		} else if jamActive && !incoming.TimingStopped {
			incoming.Served = incoming.Served.StartAt(atMs)
		}
		return
	}
	futurePenalties := (existingRem - 1) / p
	remOnCurrent := existingRem - futurePenalties*p
	servedOnCurrent := p - remOnCurrent
	if futurePenalties == int64(existing.Penalties-1)-existing.extraWaivedMs/p {
		servedOnCurrent = min(p, existing.Served.ComputeDisplayMs(atMs))
	}
	matchedExtra := min(futurePenalties, int64(incoming.Penalties)-1)
	existing.shortened = true
	existing.ShortenedToMs = servedOnCurrent
	existing.waivedMs += remOnCurrent
	existing.extraWaivedMs += matchedExtra * p
	existing.DurationMs = max(0, int64(existing.Penalties)*p-existing.waivedMs-existing.extraWaivedMs)
	if existing.RemainingMs(atMs) == 0 {
		g.endBoxTrip(existing, atMs, jam, false)
		existing.endedBySwap = markSwap
	}

	incoming.shortened = true
	incoming.ShortenedToMs = servedOnCurrent
	incoming.waivedMs = p - servedOnCurrent
	incoming.extraWaivedMs = matchedExtra * p
	incoming.DurationMs = max(0, int64(incoming.Penalties)*p-incoming.waivedMs-incoming.extraWaivedMs)
	if incoming.DurationMs == 0 {
		g.endBoxTrip(incoming, atMs, jam, false)
		incoming.endedBySwap = markSwap
	} else if jamActive && !incoming.TimingStopped {
		incoming.Served = incoming.Served.StartAt(atMs)
	}
}

// WFTDA 4.4.2: when both Jammers sit between Jams, the swap takes effect at the start of the next Jam.
func (g *Game) applyDeferredJammerSwap(jamStartMs int64) {
	home := g.openJammerBoxTrip(Home)
	away := g.openJammerBoxTrip(Away)
	if home == nil || away == nil {
		return
	}
	// Earlier-seated jammer (lower ID) is the existing jammer; later-seated jammer owes equivalent time.
	existing, incoming := home, away
	if away.ID < home.ID {
		existing, incoming = away, home
	}
	g.applyJammerSwap(incoming, existing, jamStartMs, g.currentJamID(), true, true)
}

func (g *Game) startBoxTimers(jamStartMs int64) {
	g.applyDeferredJammerSwap(jamStartMs)
	g.promoteQueuedBlockers(Home, jamStartMs, true)
	g.promoteQueuedBlockers(Away, jamStartMs, true)
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.TimingStopped || trip.InQueue {
			continue
		}
		trip.Served = trip.Served.StartAt(jamStartMs)
	}
}

func (g *Game) stopBoxTimers(jamEndMs int64) {
	g.settleBoxTrips(jamEndMs)
	for i := range g.boxTrips {
		g.boxTrips[i].Served = g.boxTrips[i].Served.StopAt(jamEndMs)
	}
}
