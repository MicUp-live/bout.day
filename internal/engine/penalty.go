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
	if err := g.validatePenaltyRequest(serverNowMs, team, skaterID, code, jam, captainServed, true); err != nil {
		return 0, err
	}
	g.nextPenaltyID++
	rec := PenaltyRecord{
		ID:            PenaltyID(g.nextPenaltyID),
		Team:          team,
		SkaterID:      skaterID,
		Code:          code,
		Jam:           jam,
		Role:          g.resolvePenaltyRole(jam, team, skaterID, captainServed),
		CaptainServed: captainServed,
	}
	g.linkPenaltyToBoxTrip(&rec)
	g.penalties[team-Home] = append(g.penalties[team-Home], rec)
	g.reconcileFoulOut(serverNowMs, team, skaterID)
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
	if err := g.validatePenaltyRequest(serverNowMs, team, skaterID, code, jam, false, false); err != nil {
		return err
	}
	sideIdx, idx, ok := g.findPenalty(id)
	if !ok {
		return ErrUnknownPenalty
	}
	rec := g.penalties[sideIdx][idx]
	oldTeam, oldSkaterID, oldCode, oldJam := rec.Team, rec.SkaterID, rec.Code, rec.Jam
	rec.Team = team
	rec.SkaterID = skaterID
	rec.Code = code
	rec.Jam = jam
	rec.Role = g.resolvePenaltyRole(jam, team, skaterID, rec.CaptainServed)
	g.syncEditedPenaltyBoxTrip(&rec, oldTeam, oldSkaterID, oldCode, oldJam)
	if sideIdx == int(team-Home) {
		g.penalties[sideIdx][idx] = rec
	} else {
		g.penalties[sideIdx] = append(g.penalties[sideIdx][:idx], g.penalties[sideIdx][idx+1:]...)
		g.penalties[team-Home] = append(g.penalties[team-Home], rec)
	}
	if oldTeam != team || oldSkaterID != skaterID {
		g.reconcileFoulOut(serverNowMs, oldTeam, oldSkaterID)
		g.reconcileFoulOut(serverNowMs, team, skaterID)
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) RemovePenalty(serverNowMs int64, id PenaltyID) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseRegulationEnded {
		return ErrInvalidTransition
	}
	sideIdx, idx, ok := g.findPenalty(id)
	if !ok {
		return ErrUnknownPenalty
	}
	rec := g.penalties[sideIdx][idx]
	if rec.BoxTripID != 0 {
		g.removeBoxTripPenaltyCode(rec.BoxTripID, rec.Code)
	}
	g.penalties[sideIdx] = append(g.penalties[sideIdx][:idx], g.penalties[sideIdx][idx+1:]...)
	g.reconcileFoulOut(serverNowMs, rec.Team, rec.SkaterID)
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) validatePenaltyRequest(serverNowMs int64, team TeamSide, skaterID, code string, jam JamID, captainServed, checkCaptain bool) error {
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
	return g.validatePenaltyRosterTarget(team, skaterID, captainServed, checkCaptain)
}

func (g *Game) validatePenaltyRosterTarget(team TeamSide, skaterID string, captainServed, checkCaptain bool) error {
	if len(g.rosters[team-Home]) == 0 {
		return nil
	}
	s, ok := g.findSkater(team, skaterID)
	if !ok {
		return ErrUnknownSkater
	}
	if checkCaptain && captainServed && !s.Captain {
		return ErrInvalidPenaltyTarget
	}
	return nil
}

func (g *Game) resolvePenaltyRole(jam JamID, team TeamSide, skaterID string, captainServed bool) SkaterRole {
	if captainServed {
		// WFTDA 5.4 / C5.4.A: captain serves team-staff or uncertain-recipient penalties as a Blocker.
		return RoleBlocker
	}
	if role := g.skaterRoleForJam(jam, team, skaterID); role != "" {
		return role
	}
	return RoleBlocker
}

func (g *Game) findPenalty(id PenaltyID) (sideIdx, idx int, ok bool) {
	for sideIdx = range 2 {
		for idx, rec := range g.penalties[sideIdx] {
			if rec.ID == id {
				return sideIdx, idx, true
			}
		}
	}
	return 0, 0, false
}

func (g *Game) linkPenaltyToBoxTrip(rec *PenaltyRecord) {
	// Link codes to open trips first, then ended trips in the same jam, so late PLT entry does not leave penalties appearing unserved.
	if g.attachPenaltyToMatchingTrip(rec, false) {
		return
	}
	g.attachPenaltyToMatchingTrip(rec, true)
}

func (g *Game) attachPenaltyToMatchingTrip(rec *PenaltyRecord, ended bool) bool {
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if !penaltyMatchesBoxTrip(*trip, *rec, ended) {
			continue
		}
		trip.PenaltyCodes = append(trip.PenaltyCodes, rec.Code)
		rec.BoxTripID = trip.ID
		return true
	}
	return false
}

func penaltyMatchesBoxTrip(trip BoxTrip, rec PenaltyRecord, ended bool) bool {
	if trip.Ended != ended || trip.Team != rec.Team || len(trip.PenaltyCodes) >= trip.Penalties {
		return false
	}
	if trip.SkaterID != rec.SkaterID && activeBoxSkater(trip) != rec.SkaterID {
		return false
	}
	return !ended || trip.StartedInJam == rec.Jam || trip.EndedInJam == rec.Jam
}

func (g *Game) syncEditedPenaltyBoxTrip(rec *PenaltyRecord, oldTeam TeamSide, oldSkaterID, oldCode string, oldJam JamID) {
	if rec.Team == oldTeam && rec.SkaterID == oldSkaterID && rec.Jam == oldJam {
		if rec.BoxTripID != 0 && rec.Code != oldCode {
			g.replaceBoxTripPenaltyCode(rec.BoxTripID, oldCode, rec.Code)
		}
		return
	}
	if rec.BoxTripID != 0 {
		g.removeBoxTripPenaltyCode(rec.BoxTripID, oldCode)
		rec.BoxTripID = 0
	}
	g.linkPenaltyToBoxTrip(rec)
}

func (g *Game) replaceBoxTripPenaltyCode(tripID BoxTripID, oldCode, newCode string) {
	for i := range g.boxTrips {
		if g.boxTrips[i].ID != tripID {
			continue
		}
		for j, c := range g.boxTrips[i].PenaltyCodes {
			if c == oldCode {
				g.boxTrips[i].PenaltyCodes[j] = newCode
				return
			}
		}
		return
	}
}

func (g *Game) removeBoxTripPenaltyCode(tripID BoxTripID, code string) {
	for i := range g.boxTrips {
		if g.boxTrips[i].ID != tripID {
			continue
		}
		codes := g.boxTrips[i].PenaltyCodes
		for j, c := range codes {
			if c == code {
				g.boxTrips[i].PenaltyCodes = append(codes[:j], codes[j+1:]...)
				return
			}
		}
		return
	}
}

func (g *Game) reconcileFoulOut(serverNowMs int64, team TeamSide, skaterID string) {
	if g.rules.FoulOutLimit <= 0 {
		return
	}
	count := 0
	for _, p := range g.penalties[team-Home] {
		if p.SkaterID == skaterID {
			count++
		}
	}
	if count >= g.rules.FoulOutLimit {
		g.markRemoved(team, skaterID, "foul_out")
		g.markOpenTripsRemoved(serverNowMs, team, skaterID)
		return
	}
	g.clearFoulOutIfNeeded(team, skaterID)
}

func (g *Game) clearFoulOutIfNeeded(team TeamSide, skaterID string) {
	cleared := false
	if s, ok := g.findSkater(team, skaterID); ok {
		if s.FouledOut {
			s.FouledOut = false
			cleared = true
		}
	} else if st, ok := g.unrostered[team-Home][skaterID]; ok && st.FouledOut {
		st.FouledOut = false
		g.unrostered[team-Home][skaterID] = st
		cleared = true
	}
	if !cleared || g.isRemovedFromPlay(team, skaterID) {
		return
	}
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if !trip.Ended && trip.Team == team && activeBoxSkater(*trip) == skaterID {
			trip.RemovedFromPlay = false
			trip.StandingBesideBox = false
		}
	}
}
