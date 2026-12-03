package engine

import (
	"errors"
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
	Penalties          int
	DurationMs         int64
	Served             ClockAnchor
	TimingStopped      bool
	Ended              bool
	StartedInJam       JamID
	StartedBetweenJams bool
	EndedInJam         JamID
	EndedBetweenJams   bool
	// EndedAtExpiry marks an end caused by jam time running out, which clock undo may reverse; tracker ends are never reversed by undo.
	EndedAtExpiry bool
}

func (b BoxTrip) RemainingMs(serverNowMs int64) int64 {
	return max(0, b.DurationMs-b.Served.ComputeDisplayMs(serverNowMs))
}

func (b BoxTrip) expiryMs() (int64, bool) {
	if b.Ended || !b.Served.Running {
		return 0, false
	}
	return b.Served.StartedAtServerMs + max(0, b.DurationMs-b.Served.BaseMs), true
}

func (g *Game) StartBoxTrip(serverNowMs int64, team TeamSide, skaterID string, penalties int) (BoxTripID, error) {
	if serverNowMs < g.lastCommandMs {
		return 0, ErrStaleTransition
	}
	if team != Home && team != Away {
		return 0, ErrUnknownTeam
	}
	if penalties < 1 {
		return 0, ErrInvalidPenaltyCount
	}
	g.settleBoxTrips(g.boxTimeLimitMs(serverNowMs))
	if g.skaterHasOpenTrip(team, skaterID, 0) {
		return 0, ErrSkaterAlreadyInBox
	}
	trip := BoxTrip{
		ID:                 BoxTripID(len(g.boxTrips) + 1),
		Team:               team,
		SkaterID:           skaterID,
		Penalties:          penalties,
		DurationMs:         int64(penalties) * g.rules.PenaltyDurationMs,
		StartedInJam:       g.currentJamID(),
		StartedBetweenJams: g.state.Phase != PhaseJam,
	}
	if g.state.Phase == PhaseJam {
		trip.Served = trip.Served.StartAt(serverNowMs)
	}
	g.boxTrips = append(g.boxTrips, trip)
	return trip.ID, nil
}

func (g *Game) AddBoxTripPenalty(serverNowMs int64, id BoxTripID) error {
	return g.changeBoxTripPenalties(serverNowMs, id, 1)
}

func (g *Game) RemoveBoxTripPenalty(serverNowMs int64, id BoxTripID) error {
	return g.changeBoxTripPenalties(serverNowMs, id, -1)
}

func (g *Game) changeBoxTripPenalties(serverNowMs int64, id BoxTripID, delta int) error {
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	if trip.Penalties+delta < 1 {
		return ErrInvalidPenaltyCount
	}
	trip.Penalties += delta
	trip.DurationMs = int64(trip.Penalties) * g.rules.PenaltyDurationMs
	if trip.RemainingMs(serverNowMs) == 0 {
		// Mirrors CRG BoxTripImpl ending a trip once its clock is at its end; the overserved time stays on the closed trip.
		g.endBoxTrip(trip, serverNowMs, g.currentJamID(), g.state.Phase != PhaseJam)
	}
	return nil
}

func (g *Game) SetBoxTripTimingStopped(serverNowMs int64, id BoxTripID, stopped bool) error {
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	trip.TimingStopped = stopped
	if stopped {
		trip.Served = trip.Served.StopAt(serverNowMs)
	} else if g.state.Phase == PhaseJam {
		trip.Served = trip.Served.StartAt(serverNowMs)
	}
	return nil
}

// EndBoxTrip is the tracker's early release, such as both jammers seated (WFTDA 4.4); time running out ends a trip on its own.
func (g *Game) EndBoxTrip(serverNowMs int64, id BoxTripID) error {
	trip, err := g.openBoxTrip(serverNowMs, id)
	if err != nil {
		return err
	}
	g.endBoxTrip(trip, serverNowMs, g.currentJamID(), g.state.Phase != PhaseJam)
	return nil
}

// Reads take the time so a trip whose time ran out since the last command reads as ended at its expiry, not as a clock still running past zero.
func (g *Game) BoxTrip(serverNowMs int64, id BoxTripID) (BoxTrip, bool) {
	if id < 1 || int(id) > len(g.boxTrips) {
		return BoxTrip{}, false
	}
	trip := g.boxTrips[id-1]
	g.settleBoxTrip(&trip, g.boxTimeLimitMs(serverNowMs))
	return trip, true
}

func (g *Game) BoxTrips(serverNowMs int64) []BoxTrip {
	trips := make([]BoxTrip, len(g.boxTrips))
	limitMs := g.boxTimeLimitMs(serverNowMs)
	for i, trip := range g.boxTrips {
		g.settleBoxTrip(&trip, limitMs)
		trips[i] = trip
	}
	return trips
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

func (g *Game) skaterHasOpenTrip(team TeamSide, skaterID string, except BoxTripID) bool {
	if skaterID == "" {
		return false
	}
	for _, trip := range g.boxTrips {
		if trip.ID != except && !trip.Ended && trip.Team == team && trip.SkaterID == skaterID {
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
	for i := range g.boxTrips {
		g.settleBoxTrip(&g.boxTrips[i], limitMs)
	}
}

// Mirrors CRG BoxTripImpl ending the trip when its clock reaches the end during a jam; Served stops at DurationMs.
func (g *Game) settleBoxTrip(trip *BoxTrip, limitMs int64) {
	expiryMs, ok := trip.expiryMs()
	if !ok || g.state.Phase != PhaseJam || expiryMs > limitMs {
		return
	}
	g.endBoxTrip(trip, expiryMs, g.currentJamID(), false)
	trip.EndedAtExpiry = true
}

func (g *Game) startBoxTimers(jamStartMs int64) {
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.TimingStopped {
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
