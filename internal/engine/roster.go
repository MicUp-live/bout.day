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
	ExpelledJam    JamID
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
	ExpelledJam       JamID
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
	if err := validateRosterEntries(skaters); err != nil {
		return err
	}
	existing := make(map[string]Skater, len(g.rosters[team-Home]))
	for _, s := range g.rosters[team-Home] {
		existing[s.ID] = s
	}
	cleaned := make([]Skater, len(skaters))
	for i, s := range skaters {
		if prev, ok := existing[s.ID]; ok {
			mergeStatusFlags(&s, prev.status())
		}
		if prevU, ok := g.unrostered[team-Home][s.ID]; ok {
			mergeStatusFlags(&s, prevU)
		}
		cleaned[i] = s
	}
	for _, s := range cleaned {
		delete(g.unrostered[team-Home], s.ID)
	}
	g.rosters[team-Home] = cleaned
	return nil
}

func validateRosterEntries(skaters []Skater) error {
	seenIDs := make(map[string]bool, len(skaters))
	seenNumbers := make(map[string]bool, len(skaters))
	for _, s := range skaters {
		if s.ID == "" || s.Number == "" || seenIDs[s.ID] || seenNumbers[s.Number] {
			return ErrInvalidRoster
		}
		seenIDs[s.ID] = true
		seenNumbers[s.Number] = true
	}
	return nil
}

func (s Skater) status() unrosteredStatus {
	return unrosteredStatus{
		FouledOut: s.FouledOut, Expelled: s.Expelled, ExpelledJam: s.ExpelledJam, SafetyRemoved: s.SafetyRemoved,
		InjurySitOut: s.InjurySitOut, PeriodInjuries: s.PeriodInjuries,
		RemovedPeriod: s.RemovedPeriod, injuryRecordedJam: s.injuryRecordedJam,
	}
}

func mergeStatusFlags(s *Skater, prev unrosteredStatus) {
	s.FouledOut = s.FouledOut || prev.FouledOut
	s.Expelled = s.Expelled || prev.Expelled
	if s.ExpelledJam == (JamID{}) {
		s.ExpelledJam = prev.ExpelledJam
	}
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
	if _, err := collectUniqueLineupIDs(jammerID, pivotID, blockerIDs); err != nil {
		return err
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

func collectUniqueLineupIDs(jammerID, pivotID string, blockerIDs []string) ([]string, error) {
	seen := make(map[string]bool, 2+len(blockerIDs))
	ids := make([]string, 0, 2+len(blockerIDs))
	if jammerID != "" {
		seen[jammerID] = true
		ids = append(ids, jammerID)
	}
	if pivotID != "" {
		if seen[pivotID] {
			return nil, ErrInvalidLineup
		}
		seen[pivotID] = true
		ids = append(ids, pivotID)
	}
	for _, id := range blockerIDs {
		if id == "" || seen[id] {
			return nil, ErrInvalidLineup
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func (g *Game) RemoveSkaterFromPlay(serverNowMs int64, team TeamSide, skaterID, reason string) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if skaterID == "" {
		return ErrUnknownSkater
	}
	var expJam JamID
	switch reason {
	case "expulsion":
		expJam = g.currentJamID()
	case "foul_out", "safety":
	default:
		return ErrInvalidRemovalReason
	}
	g.markRemoved(team, skaterID, reason, expJam)
	g.markOpenTripsRemoved(serverNowMs, team, skaterID)
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) RestoreSkaterToPlay(at int64, team TeamSide, id string) error {
	if at < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if sk, ok := g.findSkater(team, id); ok {
		sk.Expelled, sk.ExpelledJam, sk.SafetyRemoved = false, JamID{}, false
	} else if st, ok := g.unrostered[team-Home][id]; ok {
		st.Expelled, st.ExpelledJam, st.SafetyRemoved = false, JamID{}, false
		g.unrostered[team-Home][id] = st
	} else {
		return ErrUnknownSkater
	}
	g.settleBoxTrips(g.boxTimeLimitMs(at))
	if !g.isRemovedFromPlay(team, id) {
		for i := range g.boxTrips {
			b := &g.boxTrips[i]
			if !b.Ended && b.Team == team && activeBoxSkater(*b) == id {
				b.RemovedFromPlay, b.StandingBesideBox = false, false
			}
		}
	}
	g.lastCommandMs = at
	return nil
}

func (g *Game) RecordSkaterInjury(serverNowMs int64, jam JamID, team TeamSide, skaterID string, jamStopping bool) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if team != Home && team != Away {
		return ErrUnknownTeam
	}
	if _, ok := g.jamScores[jam]; !ok {
		return ErrUnknownJam
	}
	if skaterID == "" {
		return ErrUnknownSkater
	}
	if !jamStopping {
		g.lastCommandMs = serverNowMs
		return nil
	}

	snapshot := g.captureUndo(TransitionRecordSkaterInjury)
	g.applySkaterInjury(team, skaterID, jam)
	if g.state.Phase == PhaseJam && jam == g.currentJamID() {
		g.state.InjuryReported = true
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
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

func (g *Game) markRemoved(team TeamSide, skaterID, reason string, expJam JamID) {
	if s, ok := g.findSkater(team, skaterID); ok {
		switch reason {
		case "foul_out":
			s.FouledOut = true
		case "expulsion":
			s.Expelled = true
			s.ExpelledJam = expJam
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
		st.ExpelledJam = expJam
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

func (g *Game) SkaterIneligible(team TeamSide, id string, period int) bool {
	return (team == Home || team == Away) && g.isIneligibleInJam(team, id, period)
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
		s.InjurySitOut = g.rules.InjurySitOutJams
		if s.injuryRecordedJam != jam {
			s.PeriodInjuries++
			if g.removesForInjuries(s.PeriodInjuries) {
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
	st.InjurySitOut = g.rules.InjurySitOutJams
	if st.injuryRecordedJam != jam {
		st.PeriodInjuries++
		if g.removesForInjuries(st.PeriodInjuries) {
			st.RemovedPeriod = jam.Period
		}
		st.injuryRecordedJam = jam
	}
	g.unrostered[team-Home][skaterID] = st
}

func (g *Game) removesForInjuries(periodInjuries int) bool {
	return g.rules.MaxInjuriesPerPeriod > 0 && periodInjuries >= g.rules.MaxInjuriesPerPeriod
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

func (g *Game) hasActiveOpposingJammer(jam JamID, team TeamSide) bool {
	other := TeamSide(otherTeamIndex(team)) + Home
	if g.lineups == nil {
		// Missing PLT data is not evidence of an absent jammer.
		return true
	}
	pair, ok := g.lineups[jam]
	if !ok {
		return true
	}
	otherLineup := pair[other-Home]
	if otherLineup.JammerID == "" {
		return otherLineup.PivotID == "" && len(otherLineup.BlockerIDs) == 0
	}
	activeJammer := otherLineup.JammerID
	if js := g.jamScores[jam]; js != nil && js.teams[other-Home].StarPassTrip != 0 && otherLineup.PivotID != "" {
		activeJammer = otherLineup.PivotID
	}
	if g.skaterHasOpenTrip(other, activeJammer, 0) {
		return false
	}
	return !g.isIneligibleInJam(other, activeJammer, jam.Period)
}

func (g *Game) restoreInjurySnapshots(rosters [2][]Skater, unrostered [2]map[string]unrosteredStatus) {
	for t := range g.rosters {
		prevRoster := make(map[string]Skater, len(rosters[t]))
		for _, s := range rosters[t] {
			prevRoster[s.ID] = s
		}
		g.restoreTeamRosterInjuries(t, prevRoster, unrostered[t])
		g.restoreTeamUnrosteredInjuries(t, unrostered[t])
	}
}

func (g *Game) restoreTeamRosterInjuries(team int, prevRoster map[string]Skater, prevUnrostered map[string]unrosteredStatus) {
	for j := range g.rosters[team] {
		s := &g.rosters[team][j]
		if prev, ok := prevRoster[s.ID]; ok {
			s.InjurySitOut, s.PeriodInjuries, s.RemovedPeriod, s.injuryRecordedJam = prev.InjurySitOut, prev.PeriodInjuries, prev.RemovedPeriod, prev.injuryRecordedJam
		} else if prevU, ok := prevUnrostered[s.ID]; ok {
			s.InjurySitOut, s.PeriodInjuries, s.RemovedPeriod, s.injuryRecordedJam = prevU.InjurySitOut, prevU.PeriodInjuries, prevU.RemovedPeriod, prevU.injuryRecordedJam
		} else {
			s.InjurySitOut, s.PeriodInjuries, s.RemovedPeriod, s.injuryRecordedJam = 0, 0, 0, JamID{}
		}
	}
}

func (g *Game) restoreTeamUnrosteredInjuries(team int, prevUnrostered map[string]unrosteredStatus) {
	for id, st := range g.unrostered[team] {
		if prevU, ok := prevUnrostered[id]; ok {
			st.InjurySitOut, st.PeriodInjuries, st.RemovedPeriod, st.injuryRecordedJam = prevU.InjurySitOut, prevU.PeriodInjuries, prevU.RemovedPeriod, prevU.injuryRecordedJam
		} else {
			st.InjurySitOut, st.PeriodInjuries, st.RemovedPeriod, st.injuryRecordedJam = 0, 0, 0, JamID{}
		}
		g.unrostered[team][id] = st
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
	if l.JammerID == "" && l.PivotID == "" && len(l.BlockerIDs) == 0 {
		return "", "", nil, false
	}
	return l.JammerID, l.PivotID, slices.Clone(l.BlockerIDs), true
}
