package engine

import (
	"errors"
	"slices"
)

type SkaterRole string

const (
	RoleJammer  SkaterRole = "jammer"
	RolePivot   SkaterRole = "pivot"
	RoleBlocker SkaterRole = "blocker"
)

var (
	ErrRosterLimitExceeded   = errors.New("team roster exceeds the maximum skater limit")
	ErrInvalidRoster         = errors.New("team roster contains invalid, duplicate, or conflicting skater entries")
	ErrUnknownSkater         = errors.New("skater does not exist on the team roster")
	ErrInvalidLineup         = errors.New("jam lineup violates WFTDA skater count, role, or eligibility limits")
	ErrNoUnpenalizedBlocker  = errors.New("team must field at least one blocker not serving a penalty")
	ErrUnauthorizedRequester = errors.New("only a designated captain or alternate may request a team timeout or review")
	ErrRequesterPenalized    = errors.New("a penalized captain or alternate cannot request a team timeout or review")
	ErrInvalidRemovalReason  = errors.New("invalid skater removal reason")
)

type Skater struct {
	ID             string
	Number         string
	Name           string
	Captain        bool
	Alternate      bool
	FouledOut      bool
	Expelled       bool
	SafetyRemoved  bool
	InjurySitOut   int
	PeriodInjuries int
	RemovedPeriod  int

	injuryRecordedJam JamID
}

func (s Skater) Eligible(period int) bool {
	if s.FouledOut || s.Expelled || s.SafetyRemoved || s.InjurySitOut > 0 {
		return false
	}
	return s.RemovedPeriod == 0 || s.RemovedPeriod != period
}

type jamLineup struct {
	JammerID   string
	PivotID    string
	BlockerIDs []string
}

type unrosteredStatus struct {
	FouledOut         bool
	Expelled          bool
	SafetyRemoved     bool
	InjurySitOut      int
	PeriodInjuries    int
	RemovedPeriod     int
	injuryRecordedJam JamID
}

func (u unrosteredStatus) eligible(period int) bool {
	if u.FouledOut || u.Expelled || u.SafetyRemoved || u.InjurySitOut > 0 {
		return false
	}
	return u.RemovedPeriod == 0 || u.RemovedPeriod != period
}

func (g *Game) SetTeamRoster(team TeamSide, skaters []Skater) error {
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if g.state.Phase == PhaseRegulationEnded {
		return ErrInvalidTransition
	}
	if g.rules.MaxRosterSize > 0 && len(skaters) > g.rules.MaxRosterSize {
		return ErrRosterLimitExceeded
	}
	seenIDs := make(map[string]bool, len(skaters))
	seenNumbers := make(map[string]bool, len(skaters))
	captains, alternates := 0, 0
	existing := make(map[string]Skater, len(g.rosters[team-Home]))
	for _, s := range g.rosters[team-Home] {
		existing[s.ID] = s
	}
	cleaned := make([]Skater, len(skaters))
	for i, s := range skaters {
		if s.ID == "" || s.Number == "" || seenIDs[s.ID] || seenNumbers[s.Number] {
			return ErrInvalidRoster
		}
		if s.Captain && s.Alternate {
			return ErrInvalidRoster
		}
		seenIDs[s.ID] = true
		seenNumbers[s.Number] = true
		if s.Captain {
			captains++
		}
		if s.Alternate {
			alternates++
		}
		if captains > 1 || alternates > 1 {
			return ErrInvalidRoster
		}
		if prev, ok := existing[s.ID]; ok {
			s.FouledOut = s.FouledOut || prev.FouledOut
			s.Expelled = s.Expelled || prev.Expelled
			s.SafetyRemoved = s.SafetyRemoved || prev.SafetyRemoved
			if s.InjurySitOut == 0 {
				s.InjurySitOut = prev.InjurySitOut
			}
			if s.injuryRecordedJam == (JamID{}) {
				s.injuryRecordedJam = prev.injuryRecordedJam
			}
			if s.PeriodInjuries == 0 {
				s.PeriodInjuries = prev.PeriodInjuries
			}
			if s.RemovedPeriod == 0 {
				s.RemovedPeriod = prev.RemovedPeriod
			}
		}
		if prevU, ok := g.unrostered[team-Home][s.ID]; ok {
			s.FouledOut = s.FouledOut || prevU.FouledOut
			s.Expelled = s.Expelled || prevU.Expelled
			s.SafetyRemoved = s.SafetyRemoved || prevU.SafetyRemoved
			if s.InjurySitOut == 0 {
				s.InjurySitOut = prevU.InjurySitOut
			}
			if s.injuryRecordedJam == (JamID{}) {
				s.injuryRecordedJam = prevU.injuryRecordedJam
			}
			if s.PeriodInjuries == 0 {
				s.PeriodInjuries = prevU.PeriodInjuries
			}
			if s.RemovedPeriod == 0 {
				s.RemovedPeriod = prevU.RemovedPeriod
			}
		}
		cleaned[i] = s
	}
	for _, s := range cleaned {
		delete(g.unrostered[team-Home], s.ID)
	}
	g.rosters[team-Home] = cleaned
	return nil
}

func (g *Game) TeamRoster(team TeamSide) []Skater {
	if team != Home && team != Away {
		return nil
	}
	return slices.Clone(g.rosters[team-Home])
}

func (g *Game) ForfeitWarning(team TeamSide) bool {
	if team != Home && team != Away {
		return false
	}
	roster := g.rosters[team-Home]
	if len(roster) == 0 || g.rules.MinEligibleSkaters <= 0 {
		return false
	}
	period := max(1, g.state.Period)
	eligible := 0
	for _, s := range roster {
		if s.Eligible(period) {
			eligible++
		}
	}
	return eligible < g.rules.MinEligibleSkaters
}

func (g *Game) SetJamLineup(jam JamID, team TeamSide, jammerID, pivotID string, blockerIDs []string) error {
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if jam.Period <= 0 || jam.Number <= 0 {
		return ErrInvalidLineup
	}
	if !g.validLineupTarget(jam) {
		return ErrInvalidTransition
	}
	if jammerID == "" {
		return ErrInvalidLineup
	}
	totalBlockers := len(blockerIDs)
	if pivotID != "" {
		totalBlockers++
	}
	if totalBlockers < 1 || totalBlockers > 4 {
		return ErrInvalidLineup
	}
	seen := map[string]bool{jammerID: true}
	if pivotID != "" {
		if seen[pivotID] {
			return ErrInvalidLineup
		}
		seen[pivotID] = true
	}
	for _, id := range blockerIDs {
		if id == "" || seen[id] {
			return ErrInvalidLineup
		}
		seen[id] = true
	}

	roster := g.rosters[team-Home]
	for id := range seen {
		if len(roster) > 0 {
			skater, ok := g.findSkater(team, id)
			if !ok {
				return ErrUnknownSkater
			}
			if !skater.Eligible(jam.Period) {
				return ErrInvalidLineup
			}
		} else if g.isIneligibleInJam(team, id, jam.Period) {
			return ErrInvalidLineup
		}
	}

	// WFTDA 2.2: at least one fielded blocker must not be serving a penalty.
	unpenalizedBlocker := false
	if pivotID != "" && !g.skaterHasOpenTrip(team, pivotID, 0) {
		unpenalizedBlocker = true
	}
	for _, id := range blockerIDs {
		if !g.skaterHasOpenTrip(team, id, 0) {
			unpenalizedBlocker = true
			break
		}
	}
	if !unpenalizedBlocker {
		return ErrNoUnpenalizedBlocker
	}

	// WFTDA 2.2.1 & C5.4.A: a jammer still serving an open box trip remains jammer for the next jam unless substituted or removed,
	// and a skater with an open box trip cannot switch between Jammer and Blocker/Pivot roles across jams.
	if jam == g.nextJamID() {
		for _, trip := range g.boxTrips {
			if trip.Ended || trip.Team != team {
				continue
			}
			activeID := activeBoxSkater(trip)
			if activeID == "" {
				continue
			}
			if trip.Role == RoleJammer {
				if !trip.RemovedFromPlay && activeID != jammerID {
					return ErrInvalidLineup
				}
				if activeID == pivotID || slices.Contains(blockerIDs, activeID) {
					return ErrInvalidLineup
				}
			} else if activeID == jammerID {
				return ErrInvalidLineup
			}
		}
	}

	if g.lineups == nil {
		g.lineups = make(map[JamID][2]jamLineup)
	}
	pair := g.lineups[jam]
	pair[team-Home] = jamLineup{
		JammerID:   jammerID,
		PivotID:    pivotID,
		BlockerIDs: slices.Clone(blockerIDs),
	}
	g.lineups[jam] = pair
	return nil
}

func (g *Game) RemoveSkaterFromPlay(serverNowMs int64, team TeamSide, skaterID, reason string) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseRegulationEnded {
		return ErrInvalidTransition
	}
	if skaterID == "" {
		return ErrUnknownSkater
	}
	switch reason {
	case "foul_out", "expulsion", "safety":
	default:
		return ErrInvalidRemovalReason
	}
	if len(g.rosters[team-Home]) > 0 {
		if _, ok := g.findSkater(team, skaterID); !ok {
			return ErrUnknownSkater
		}
	}
	g.markRemoved(team, skaterID, reason)
	g.markOpenTripsRemoved(serverNowMs, team, skaterID)
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) RecordSkaterInjury(serverNowMs int64, jam JamID, team TeamSide, skaterID string, jamStopping bool) error {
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
	if jam != g.currentJamID() {
		return ErrNotCurrentJam
	}
	if skaterID == "" {
		return ErrUnknownSkater
	}
	if len(g.rosters[team-Home]) > 0 {
		if _, ok := g.findSkater(team, skaterID); !ok {
			return ErrUnknownSkater
		}
	}
	if !jamStopping {
		g.lastCommandMs = serverNowMs
		return nil
	}

	stopCurrentJam := g.state.Phase == PhaseJam && jam == g.currentJamID()
	transition := TransitionRecordSkaterInjury
	if stopCurrentJam {
		transition = TransitionEndJam
	}
	snapshot := g.captureUndo(transition)
	g.applySkaterInjury(team, skaterID, jam)
	if stopCurrentJam {
		g.setInjury(jam, true)
		g.endJamWithSnapshot(serverNowMs, snapshot)
		return nil
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) validLineupTarget(jam JamID) bool {
	if g.state.Phase != PhaseScheduled && jam == g.currentJamID() {
		return g.state.Phase != PhaseRegulationEnded
	}
	if g.state.Phase == PhaseRegulationEnded {
		return false
	}
	return jam == g.nextJamID()
}

func (g *Game) NextJamID() JamID {
	return g.nextJamID()
}

func (g *Game) nextJamID() JamID {
	if g.state.Phase == PhaseScheduled {
		return JamID{Period: 1, Number: 1}
	}
	if g.state.Phase == PhaseBetweenPeriods && !g.state.InjuryContinuationUpcoming {
		nextNum := g.state.Jam + 1
		if g.rules.ResetJamNumberEachPeriod {
			nextNum = 1
		}
		return JamID{Period: g.state.Period + 1, Number: nextNum}
	}
	return JamID{Period: g.state.Period, Number: g.state.Jam + 1}
}

func (g *Game) findSkater(team TeamSide, skaterID string) (*Skater, bool) {
	if team != Home && team != Away {
		return nil, false
	}
	for i := range g.rosters[team-Home] {
		if g.rosters[team-Home][i].ID == skaterID {
			return &g.rosters[team-Home][i], true
		}
	}
	return nil, false
}

func (g *Game) markRemoved(team TeamSide, skaterID, reason string) {
	if s, ok := g.findSkater(team, skaterID); ok {
		switch reason {
		case "foul_out":
			s.FouledOut = true
		case "expulsion":
			s.Expelled = true
		case "safety":
			s.SafetyRemoved = true
		}
		return
	}
	if g.unrostered[team-Home] == nil {
		g.unrostered[team-Home] = make(map[string]unrosteredStatus)
	}
	st := g.unrostered[team-Home][skaterID]
	switch reason {
	case "foul_out":
		st.FouledOut = true
	case "expulsion":
		st.Expelled = true
	case "safety":
		st.SafetyRemoved = true
	}
	g.unrostered[team-Home][skaterID] = st
}

func (g *Game) markOpenTripsRemoved(serverNowMs int64, team TeamSide, skaterID string) {
	limitMs := g.boxTimeLimitMs(serverNowMs)
	jamActive := g.jamActiveAt(serverNowMs)
	g.settleBoxTrips(limitMs)
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.Team != team || activeBoxSkater(*trip) != skaterID {
			continue
		}
		trip.RemovedFromPlay = true
	}
	if jamActive {
		g.promoteQueuedBlockers(team, limitMs, jamActive)
	}
	for i := range g.boxTrips {
		trip := &g.boxTrips[i]
		if trip.Ended || trip.Team != team || activeBoxSkater(*trip) != skaterID {
			continue
		}
		if trip.InQueue && jamActive {
			// WFTDA 2025 §4.5: mid-Jam removed skater who remains In Queue stands beside the Box rather than returning to track.
			trip.StandingBesideBox = true
		}
	}
}

func (g *Game) isRemovedFromPlay(team TeamSide, skaterID string) bool {
	if skaterID == "" {
		return false
	}
	if s, ok := g.findSkater(team, skaterID); ok {
		return s.FouledOut || s.Expelled || s.SafetyRemoved
	}
	st := g.unrostered[team-Home][skaterID]
	return st.FouledOut || st.Expelled || st.SafetyRemoved
}

func (g *Game) isIneligibleInJam(team TeamSide, skaterID string, period int) bool {
	if skaterID == "" {
		return false
	}
	if s, ok := g.findSkater(team, skaterID); ok {
		return !s.Eligible(period)
	}
	if st, ok := g.unrostered[team-Home][skaterID]; ok {
		return !st.eligible(period)
	}
	return false
}

func (g *Game) applySkaterInjury(team TeamSide, skaterID string, jam JamID) {
	if s, ok := g.findSkater(team, skaterID); ok {
		s.InjurySitOut = 3
		if s.injuryRecordedJam != jam {
			s.PeriodInjuries++
			if s.PeriodInjuries >= 2 {
				s.RemovedPeriod = jam.Period
			}
			s.injuryRecordedJam = jam
		}
		return
	}
	if g.unrostered[team-Home] == nil {
		g.unrostered[team-Home] = make(map[string]unrosteredStatus)
	}
	st := g.unrostered[team-Home][skaterID]
	st.InjurySitOut = 3
	if st.injuryRecordedJam != jam {
		st.PeriodInjuries++
		if st.PeriodInjuries >= 2 {
			st.RemovedPeriod = jam.Period
		}
		st.injuryRecordedJam = jam
	}
	g.unrostered[team-Home][skaterID] = st
}

func (g *Game) advanceInjurySitOuts(endedJam JamID) {
	for i := range g.rosters {
		for j := range g.rosters[i] {
			s := &g.rosters[i][j]
			if s.InjurySitOut > 0 && s.injuryRecordedJam != endedJam {
				s.InjurySitOut--
			}
		}
	}
	for i := range g.unrostered {
		for id, st := range g.unrostered[i] {
			if st.InjurySitOut > 0 && st.injuryRecordedJam != endedJam {
				st.InjurySitOut--
				g.unrostered[i][id] = st
			}
		}
	}
}

func (g *Game) resetPeriodInjuries() {
	for i := range g.rosters {
		for j := range g.rosters[i] {
			g.rosters[i][j].PeriodInjuries = 0
			g.rosters[i][j].RemovedPeriod = 0
		}
	}
	for i := range g.unrostered {
		for id, st := range g.unrostered[i] {
			st.PeriodInjuries = 0
			st.RemovedPeriod = 0
			g.unrostered[i][id] = st
		}
	}
}

func (g *Game) skaterRoleForJam(jam JamID, team TeamSide, skaterID string) SkaterRole {
	if skaterID == "" || g.lineups == nil {
		return ""
	}
	lineup := g.lineups[jam][team-Home]
	starPassed := false
	if js := g.jamScores[jam]; js != nil && js.teams[team-Home].StarPassTrip != 0 {
		starPassed = true
	}
	if skaterID == lineup.JammerID {
		if starPassed {
			return RoleBlocker
		}
		return RoleJammer
	}
	if lineup.PivotID != "" && skaterID == lineup.PivotID {
		if starPassed {
			return RoleJammer
		}
		return RolePivot
	}
	if slices.Contains(lineup.BlockerIDs, skaterID) {
		return RoleBlocker
	}
	return ""
}

func (g *Game) boxRoleForSkater(team TeamSide, skaterID string) SkaterRole {
	if skaterID != "" {
		if g.state.Phase != PhaseJam {
			if role := g.skaterRoleForJam(g.nextJamID(), team, skaterID); role != "" {
				return role
			}
		}
		if role := g.skaterRoleForJam(g.currentJamID(), team, skaterID); role != "" {
			return role
		}
	}
	return RoleBlocker
}

func (g *Game) validateTimeoutRequester(team TeamSide, requesterSkaterID string) error {
	if requesterSkaterID == "" {
		return nil
	}
	if len(g.rosters[team-Home]) > 0 {
		s, ok := g.findSkater(team, requesterSkaterID)
		if !ok || (!s.Captain && !s.Alternate) || s.Expelled {
			return ErrUnauthorizedRequester
		}
	} else if st, ok := g.unrostered[team-Home][requesterSkaterID]; ok && st.Expelled {
		return ErrUnauthorizedRequester
	}
	if g.skaterHasOpenTrip(team, requesterSkaterID, 0) {
		return ErrRequesterPenalized
	}
	return nil
}

func (g *Game) hasActiveOpposingJammer(jam JamID, team TeamSide) bool {
	other := TeamSide(otherTeamIndex(team)) + Home
	if g.lineups == nil {
		// Without an explicit lineup, assume an opposing jammer exists so rosterless flows do not end jams early.
		return true
	}
	pair, ok := g.lineups[jam]
	if !ok {
		return true
	}
	otherLineup := pair[other-Home]
	if otherLineup.JammerID == "" {
		return true
	}
	activeJammer := otherLineup.JammerID
	if js := g.jamScores[jam]; js != nil && js.teams[other-Home].StarPassTrip != 0 && otherLineup.PivotID != "" {
		activeJammer = otherLineup.PivotID
	}
	if g.skaterHasOpenTrip(other, activeJammer, 0) {
		return true
	}
	return !g.isIneligibleInJam(other, activeJammer, jam.Period)
}

func (g *Game) isSoleActiveBlocker(jam JamID, team TeamSide, skaterID string, jamActive bool) bool {
	if !jamActive || skaterID == "" || g.lineups == nil {
		return false
	}
	pair, ok := g.lineups[jam]
	if !ok {
		return false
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
	blockers = append(blockers, lineup.BlockerIDs...)
	if !slices.Contains(blockers, skaterID) {
		return false
	}
	for _, b := range blockers {
		if b == skaterID {
			continue
		}
		if !g.skaterHasOpenTrip(team, b, 0) && !g.isIneligibleInJam(team, b, jam.Period) {
			return false
		}
	}
	return true
}

func (g *Game) restoreInjurySnapshots(rosters [2][]Skater, unrostered [2]map[string]unrosteredStatus) {
	for t := range g.rosters {
		prevRoster := make(map[string]Skater, len(rosters[t]))
		for _, s := range rosters[t] {
			prevRoster[s.ID] = s
		}
		for j := range g.rosters[t] {
			s := &g.rosters[t][j]
			if prev, ok := prevRoster[s.ID]; ok {
				s.InjurySitOut = prev.InjurySitOut
				s.PeriodInjuries = prev.PeriodInjuries
				s.RemovedPeriod = prev.RemovedPeriod
				s.injuryRecordedJam = prev.injuryRecordedJam
			} else if prevU, ok := unrostered[t][s.ID]; ok {
				s.InjurySitOut = prevU.InjurySitOut
				s.PeriodInjuries = prevU.PeriodInjuries
				s.RemovedPeriod = prevU.RemovedPeriod
				s.injuryRecordedJam = prevU.injuryRecordedJam
			} else {
				s.InjurySitOut = 0
				s.PeriodInjuries = 0
				s.RemovedPeriod = 0
				s.injuryRecordedJam = JamID{}
			}
		}
		for id, st := range g.unrostered[t] {
			if prevU, ok := unrostered[t][id]; ok {
				st.InjurySitOut = prevU.InjurySitOut
				st.PeriodInjuries = prevU.PeriodInjuries
				st.RemovedPeriod = prevU.RemovedPeriod
				st.injuryRecordedJam = prevU.injuryRecordedJam
			} else {
				st.InjurySitOut = 0
				st.PeriodInjuries = 0
				st.RemovedPeriod = 0
				st.injuryRecordedJam = JamID{}
			}
			g.unrostered[t][id] = st
		}
	}
}

func cloneUnrostered(src [2]map[string]unrosteredStatus) [2]map[string]unrosteredStatus {
	var out [2]map[string]unrosteredStatus
	for i := range src {
		if src[i] == nil {
			continue
		}
		out[i] = make(map[string]unrosteredStatus, len(src[i]))
		for k, v := range src[i] {
			out[i][k] = v
		}
	}
	return out
}

func (g *Game) JamLineup(jam JamID, team TeamSide) (jammerID, pivotID string, blockerIDs []string, ok bool) {
	if team != Home && team != Away {
		return "", "", nil, false
	}
	pair, found := g.lineups[jam]
	if !found {
		return "", "", nil, false
	}
	l := pair[team-Home]
	if l.JammerID == "" {
		return "", "", nil, false
	}
	return l.JammerID, l.PivotID, slices.Clone(l.BlockerIDs), true
}
