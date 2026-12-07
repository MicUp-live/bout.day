package engine

import (
	"errors"
	"slices"
)

type PenaltyID int

type PenaltyRecord struct {
	ID            PenaltyID
	Team          TeamSide
	SkaterID      string
	Code          string
	Jam           JamID
	Role          SkaterRole
	CaptainServed bool
	BoxTripID     BoxTripID
}

var (
	ErrInvalidPenaltyCode   = errors.New("penalty code is not a valid WFTDA penalty code")
	ErrInvalidPenaltyTarget = errors.New("captain-served penalty must target the team's designated captain")
	ErrUnknownPenalty       = errors.New("penalty does not exist")
)

var validPenaltyCodes = map[string]bool{
	"B":     true,
	"A":     true,
	"L":     true,
	"E":     true,
	"F":     true,
	"H":     true,
	"X":     true,
	"D":     true,
	"M":     true,
	"U":     true,
	"4.1.5": true,
	"P":     true,
	"C":     true,
	"N":     true,
	"I":     true,
	"G":     true,
	"?":     true,
}

func (g *Game) RecordPenalty(serverNowMs int64, team TeamSide, skaterID, code string, jam JamID, captainServed bool) (PenaltyID, error) {
	if serverNowMs < g.lastCommandMs {
		return 0, ErrStaleTransition
	}
	if team != Home && team != Away {
		return 0, ErrUnknownTeam
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseRegulationEnded {
		return 0, ErrInvalidTransition
	}
	if _, ok := g.jamScores[jam]; !ok {
		return 0, ErrUnknownJam
	}
	if skaterID == "" {
		return 0, ErrUnknownSkater
	}
	if !validPenaltyCodes[code] {
		return 0, ErrInvalidPenaltyCode
	}
	if len(g.rosters[team-Home]) > 0 {
		s, ok := g.findSkater(team, skaterID)
		if !ok {
			return 0, ErrUnknownSkater
		}
		if captainServed && !s.Captain {
			return 0, ErrInvalidPenaltyTarget
		}
	}

	role := g.skaterRoleForJam(jam, team, skaterID)
	if captainServed {
		// WFTDA 5.4 / C5.4.A: captain serves team-staff or uncertain-recipient penalties as a Blocker.
		role = RoleBlocker
	} else if role == "" {
		role = RoleBlocker
	}

	g.nextPenaltyID++
	rec := PenaltyRecord{
		ID:            PenaltyID(g.nextPenaltyID),
		Team:          team,
		SkaterID:      skaterID,
		Code:          code,
		Jam:           jam,
		Role:          role,
		CaptainServed: captainServed,
	}

	// Link codes to open trips first, then ended trips in the same jam, so late PLT entry does not leave penalties appearing unserved.
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if !trip.Ended && trip.Team == team && (trip.SkaterID == skaterID || activeBoxSkater(*trip) == skaterID) && len(trip.PenaltyCodes) < trip.Penalties {
			trip.PenaltyCodes = append(trip.PenaltyCodes, code)
			rec.BoxTripID = trip.ID
			break
		}
	}
	if rec.BoxTripID == 0 {
		for i := range g.boxTrips {
			trip := &g.boxTrips[i]
			if trip.Ended && (trip.StartedInJam == jam || trip.EndedInJam == jam) && trip.Team == team && (trip.SkaterID == skaterID || activeBoxSkater(*trip) == skaterID) && len(trip.PenaltyCodes) < trip.Penalties {
				trip.PenaltyCodes = append(trip.PenaltyCodes, code)
				rec.BoxTripID = trip.ID
				break
			}
		}
	}

	g.penalties[team-Home] = append(g.penalties[team-Home], rec)

	if g.rules.FoulOutLimit > 0 {
		count := 0
		for _, p := range g.penalties[team-Home] {
			if p.SkaterID == skaterID {
				count++
			}
		}
		if count >= g.rules.FoulOutLimit {
			g.markRemoved(team, skaterID, "foul_out")
			g.markOpenTripsRemoved(serverNowMs, team, skaterID)
		}
	}

	g.lastCommandMs = serverNowMs
	return rec.ID, nil
}

func (g *Game) SkaterPenalties(team TeamSide) []PenaltyRecord {
	if team != Home && team != Away {
		return nil
	}
	return slices.Clone(g.penalties[team-Home])
}

func (g *Game) EditPenalty(serverNowMs int64, id PenaltyID, team TeamSide, skaterID, code string, jam JamID) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseRegulationEnded {
		return ErrInvalidTransition
	}
	if _, ok := g.jamScores[jam]; !ok {
		return ErrUnknownJam
	}
	if skaterID == "" {
		return ErrUnknownSkater
	}
	if !validPenaltyCodes[code] {
		return ErrInvalidPenaltyCode
	}
	if len(g.rosters[team-Home]) > 0 {
		if _, ok := g.findSkater(team, skaterID); !ok {
			return ErrUnknownSkater
		}
	}
	for sideIdx := 0; sideIdx < 2; sideIdx++ {
		for i, rec := range g.penalties[sideIdx] {
			if rec.ID != id {
				continue
			}
			role := g.skaterRoleForJam(jam, team, skaterID)
			if role == "" {
				role = RoleBlocker
			}
			rec.Team = team
			rec.SkaterID = skaterID
			rec.Code = code
			rec.Jam = jam
			rec.Role = role
			if sideIdx == int(team-Home) {
				g.penalties[sideIdx][i] = rec
			} else {
				g.penalties[sideIdx] = append(g.penalties[sideIdx][:i], g.penalties[sideIdx][i+1:]...)
				g.penalties[team-Home] = append(g.penalties[team-Home], rec)
			}
			g.lastCommandMs = serverNowMs
			return nil
		}
	}
	return ErrUnknownPenalty
}

func (g *Game) RemovePenalty(serverNowMs int64, id PenaltyID) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseRegulationEnded {
		return ErrInvalidTransition
	}
	for sideIdx := 0; sideIdx < 2; sideIdx++ {
		for i, rec := range g.penalties[sideIdx] {
			if rec.ID != id {
				continue
			}
			g.penalties[sideIdx] = append(g.penalties[sideIdx][:i], g.penalties[sideIdx][i+1:]...)
			g.lastCommandMs = serverNowMs
			return nil
		}
	}
	return ErrUnknownPenalty
}
