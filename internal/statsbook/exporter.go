// Package statsbook fills the WFTDA StatsBook workbook from a finalized bout. Cell addresses follow the February 2025
// WFTDA layout and CRG utils/StatsbookExporter.java at 48770a1; deltas from CRG are noted where they occur.
package statsbook

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"jamline/internal/engine"
	"jamline/internal/service"
)

const (
	jamRowsPerPeriod    = 38
	maxBoxRowsPerPeriod = 40
	maxRosterRows       = 20
	maxPenaltyNumber    = 9

	sheetIGRF       = "IGRF"
	sheetScore      = "Score"
	sheetLineups    = "Lineups"
	sheetPenalties  = "Penalties"
	sheetPenaltyBox = "Penalty Box"

	roleScorekeeper          = "Scorekeeper"
	rolePenaltyLineupTracker = "Penalty Lineup Tracker"
	rolePenaltyTracker       = "Penalty Tracker"
)

// periodFirstRow is the first jam row of each period on Score and Lineups (Excel rows 4 and 46).
var periodFirstRow = [2]int{4, 46}

var boxPeriodFirstRow = [2]int{4, 47}

var igrfRole = map[string]string{
	service.RoleSBO:  "ScoreBoard Operator",
	service.RoleJT:   "Jam Timer",
	service.RoleSK:   roleScorekeeper,
	service.RoleSK1:  roleScorekeeper,
	service.RoleSK2:  roleScorekeeper,
	service.RolePLT:  rolePenaltyLineupTracker,
	service.RolePLT1: rolePenaltyLineupTracker,
	service.RolePLT2: rolePenaltyLineupTracker,
	service.RolePT:   rolePenaltyTracker,
	service.RolePT1:  rolePenaltyTracker,
	service.RolePT2:  rolePenaltyTracker,
	service.RolePBT:  "Penalty Box Timer",
}

// Filename is the WFTDA naming convention, STATS-YYYY-MM-DD_Home_vs_Away.xlsx.
func Filename(d service.StatsbookData) string {
	date := d.Bout.EventDate
	if date == "" {
		date = d.Bout.CreatedAt.UTC().Format(time.DateOnly)
	}
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, s)
	}
	return "STATS-" + date + "_" + clean(d.Teams.Home.Name) + "_vs_" + clean(d.Teams.Away.Name) + ".xlsx"
}

type writer struct {
	f   *excelize.File
	err error
}

func (w *writer) set(sheet string, col, row int, v any) {
	if w.err != nil || v == nil || v == "" {
		return
	}
	cell, err := excelize.CoordinatesToCellName(col+1, row)
	if err == nil {
		err = w.f.SetCellValue(sheet, cell, v)
	}
	w.err = err
}

func (w *writer) formula(sheet string, col, row int, f string) {
	if w.err != nil {
		return
	}
	cell, err := excelize.CoordinatesToCellName(col+1, row)
	if err == nil {
		err = w.f.SetCellFormula(sheet, cell, f)
	}
	w.err = err
}

// Export writes the bout into a copy of template and returns the .xlsx bytes.
func Export(template []byte, d service.StatsbookData) ([]byte, error) {
	f, err := excelize.OpenReader(bytes.NewReader(template), excelize.Options{UnzipSizeLimit: maxTemplateUnzipBytes})
	if err != nil {
		return nil, fmt.Errorf("open StatsBook template: %w", err)
	}
	defer f.Close()
	w := &writer{f: f}
	names := officials(d.Officials)
	fillIGRF(w, d, names)
	numbers := [2]map[string]string{numbersByID(d.Teams.Home.Roster), numbersByID(d.Teams.Away.Roster)}
	if err := fillJams(w, d.Game, numbers); err != nil {
		return nil, err
	}
	fillPenalties(w, d)
	fillPenaltyBox(w, d, numbers)
	if w.err != nil {
		return nil, w.err
	}
	// The IGRF has no sanctioning field, so the body rides in the document properties the WFTDA repository reads.
	if err := f.SetDocProps(&excelize.DocProperties{Subject: d.Bout.SanctioningBody, Title: d.Bout.Title, Creator: "JamLine"}); err != nil {
		return nil, err
	}
	// The template's cached formula results are blank; ask Excel and LibreOffice to recompute totals on open.
	if err := f.SetCalcProps(&excelize.CalcPropsOptions{FullCalcOnLoad: ptr(true)}); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ptr[T any](v T) *T { return &v }

func numbersByID(roster []service.RosterSkater) map[string]string {
	m := make(map[string]string, len(roster))
	for _, s := range roster {
		m[s.ID] = s.Number
	}
	return m
}

func officials(list []service.StatsbookOfficial) map[string][]string {
	m := map[string][]string{}
	for _, o := range list {
		m[o.Role] = append(m[o.Role], o.Name)
	}
	return m
}

func first(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, " / ")
}

func fillIGRF(w *writer, d service.StatsbookData, names map[string][]string) {
	w.set(sheetIGRF, 1, 3, d.Bout.Venue)
	w.set(sheetIGRF, 1, 5, d.Bout.Title)
	if day, err := time.Parse(time.DateOnly, d.Bout.EventDate); err == nil {
		w.set(sheetIGRF, 1, 7, day)
	}
	for i, t := range []service.TeamInfo{d.Teams.Home, d.Teams.Away} {
		col := 1 + 7*i
		w.set(sheetIGRF, col, 11, t.Name)
		w.set(sheetIGRF, col, 12, t.ColorHex)
		roster := sortedRoster(t.Roster)
		for j, sk := range roster[:min(len(roster), maxRosterRows)] {
			w.set(sheetIGRF, col, 14+j, sk.Number)
			w.set(sheetIGRF, col+1, 14+j, sk.Name)
		}
	}
	// Section 4 starts at the Head NSO row (60); station officials follow in claim order with their WFTDA role names.
	row := 61
	for _, o := range d.Officials {
		if row > 79 {
			break
		}
		w.set(sheetIGRF, 0, row, igrfRole[o.Role])
		w.set(sheetIGRF, 2, row, o.Name)
		row++
	}
	// Sheet headers that CRG fills from its officials roster: scorekeepers, lineup trackers, penalty and box trackers.
	for _, row := range []int{1, 43} {
		w.set(sheetScore, 11, row, first(slices.Concat(names[service.RoleSK1], names[service.RoleSK])))
		w.set(sheetScore, 30, row, first(slices.Concat(names[service.RoleSK2], names[service.RoleSK])))
		w.set(sheetLineups, 15, row, first(slices.Concat(names[service.RolePLT1], names[service.RolePLT])))
		w.set(sheetLineups, 41, row, first(slices.Concat(names[service.RolePLT2], names[service.RolePLT])))
	}
	w.set(sheetPenalties, 13, 1, first(slices.Concat(names[service.RolePT1], names[service.RolePT])))
	w.set(sheetPenalties, 41, 1, first(slices.Concat(names[service.RolePT2], names[service.RolePT])))
	for _, row := range []int{1, 44} {
		w.set(sheetPenaltyBox, 11, row, first(names[service.RolePBT]))
		w.set(sheetPenaltyBox, 28, row, first(names[service.RolePBT]))
	}
}

func sortedRoster(src []service.RosterSkater) []service.RosterSkater {
	roster := slices.Clone(src)
	slices.SortFunc(roster, func(a, b service.RosterSkater) int { return strings.Compare(a.Number, b.Number) })
	return roster
}

func fillJams(w *writer, g *engine.Game, numbers [2]map[string]string) error {
	used := [2]int{}
	for _, id := range g.JamIDs() {
		if id.Period < 1 || id.Period > 2 {
			continue
		}
		p := id.Period - 1
		var scores [2]engine.TeamJamScore
		starPass := false
		for i, side := range []engine.TeamSide{engine.Home, engine.Away} {
			scores[i], _ = g.TeamJamScore(id, side)
			starPass = starPass || scores[i].StarPassTrip != 0
		}
		rows := 1
		if starPass {
			rows = 2
		}
		if used[p]+rows > jamRowsPerPeriod {
			return fmt.Errorf("StatsBook needs %d more row(s) in period %d", used[p]+rows-jamRowsPerPeriod, id.Period)
		}
		row := periodFirstRow[p] + used[p]
		used[p] += rows
		for i, side := range []engine.TeamSide{engine.Home, engine.Away} {
			jammer, pivot, blockers, _ := g.JamLineup(id, side)
			num := func(id string) string { return numbers[i][id] }
			fillScoreTeamJam(w, scoreJamContext{
				base:     19 * i,
				row:      row,
				jam:      id.Number,
				score:    scores[i],
				jamHasSP: starPass,
				jammer:   num(jammer),
				pivot:    num(pivot),
			})
			fillLineupsTeamJam(w, 26*i, row, scores[i].StarPassTrip != 0, num(jammer), num(pivot), mapNums(blockers, num))
		}
	}
	return nil
}

func mapNums(ids []string, num func(string) string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = num(id)
	}
	return out
}

func mark(b bool) string {
	if b {
		return "X"
	}
	return ""
}

type scoreJamContext struct {
	base     int
	row      int
	jam      int
	score    engine.TeamJamScore
	jamHasSP bool
	jammer   string
	pivot    string
}

// fillScoreTeamJam mirrors CRG fillScoreTeamJam: trip k lands in column base+5+k, points scored after the star pass go
// on the SP row, and trips past 10 collapse into one summed formula in the last trip column.
func fillScoreTeamJam(w *writer, ctx scoreJamContext) {
	fillScoreHeader(w, ctx)
	fillScoreTrips(w, ctx)
}

func fillScoreHeader(w *writer, ctx scoreJamContext) {
	s := ctx.score
	w.set(sheetScore, ctx.base, ctx.row, ctx.jam)
	w.set(sheetScore, ctx.base+1, ctx.row, ctx.jammer)
	if ctx.jamHasSP {
		if s.StarPassTrip != 0 {
			w.set(sheetScore, ctx.base, ctx.row+1, "SP")
			w.set(sheetScore, ctx.base+1, ctx.row+1, ctx.pivot)
		} else {
			w.set(sheetScore, ctx.base, ctx.row+1, "SP*")
		}
	}
	w.set(sheetScore, ctx.base+2, ctx.row, mark(s.Lost))
	w.set(sheetScore, ctx.base+3, ctx.row, mark(s.Lead))
	w.set(sheetScore, ctx.base+4, ctx.row, mark(s.Calloff))
	w.set(sheetScore, ctx.base+5, ctx.row, mark(s.Injury))
	if len(s.Trips) <= 1 && !s.ImmediateScoring {
		w.set(sheetScore, ctx.base+6, ctx.row, "X")
	}
}

func fillScoreTrips(w *writer, ctx scoreJamContext) {
	s := ctx.score
	startK := 2
	if s.ImmediateScoring && len(s.Trips) >= 1 {
		fillImmediateTrip2(w, ctx)
		startK = 3
	}
	var overflow [2][]string
	for k := startK; k <= len(s.Trips); k++ {
		fillScoreTrip(w, ctx, k, &overflow)
	}
	if len(overflow[0]) > 0 {
		w.formula(sheetScore, ctx.base+15, ctx.row, strings.Join(overflow[0], "+"))
	}
	if ctx.jamHasSP && s.StarPassTrip != 0 && len(overflow[1]) > 0 {
		w.formula(sheetScore, ctx.base+15, ctx.row+1, strings.Join(overflow[1], "+"))
	}
}

func fillScoreTrip(w *writer, ctx scoreJamContext, k int, overflow *[2][]string) {
	s := ctx.score
	before, after := tripSplitPoints(s.Trips[k-1], k, s.StarPassTrip)
	preSP := s.StarPassTrip == 0 || k <= s.StarPassTrip
	postSP := ctx.jamHasSP && s.StarPassTrip != 0 && k >= s.StarPassTrip
	if k >= 10 {
		if preSP {
			overflow[0] = append(overflow[0], strconv.Itoa(before))
		}
		if postSP {
			overflow[1] = append(overflow[1], strconv.Itoa(after))
		}
		return
	}
	col := ctx.base + 5 + k
	if preSP {
		w.set(sheetScore, col, ctx.row, before)
	}
	if postSP {
		w.set(sheetScore, col, ctx.row+1, after)
	}
}

// Per the WFTDA StatsBook Manual, Overtime/immediate-scoring Initial Trip points share the Trip 2 column (base+7)
// because column base+6 is NI and non-blank NI zeroes Jam Total in the sheet formula.
func fillImmediateTrip2(w *writer, ctx scoreJamContext) {
	s := ctx.score
	col := ctx.base + 7
	b1, a1 := tripSplitPoints(s.Trips[0], 1, s.StarPassTrip)
	if len(s.Trips) == 1 {
		w.set(sheetScore, col, ctx.row, b1)
		if ctx.jamHasSP && s.StarPassTrip == 1 {
			w.set(sheetScore, col, ctx.row+1, a1)
		}
		return
	}
	b2, a2 := tripSplitPoints(s.Trips[1], 2, s.StarPassTrip)
	if s.StarPassTrip == 1 {
		w.set(sheetScore, col, ctx.row, b1)
	} else {
		writeCombinedTripPoints(w, col, ctx.row, b1, b2)
	}
	if !ctx.jamHasSP || s.StarPassTrip == 0 || s.StarPassTrip > 2 {
		return
	}
	if s.StarPassTrip == 2 {
		w.set(sheetScore, col, ctx.row+1, a2)
		return
	}
	writeCombinedTripPoints(w, col, ctx.row+1, a1, a2)
}

func writeCombinedTripPoints(w *writer, col, row, firstPts, secondPts int) {
	if firstPts > 0 {
		w.formula(sheetScore, col, row, fmt.Sprintf("%d+%d", firstPts, secondPts))
		return
	}
	w.set(sheetScore, col, row, secondPts)
}

func tripSplitPoints(t engine.TripScore, k, starPassTrip int) (before, after int) {
	if starPassTrip != 0 && k > starPassTrip {
		return 0, t.BeforeStarPass + t.AfterStarPass
	}
	return t.BeforeStarPass, t.AfterStarPass
}

// fillLineupsTeamJam mirrors CRG fillLineupsTeamJam without box-trip symbols (JamLine tracks box trips on the Penalty
// Box sheet's source data, not per fielding). The jammer number itself comes from the Score sheet's formula.
func fillLineupsTeamJam(w *writer, c, row int, starPassed bool, jammer, pivot string, blockers []string) {
	noPivot := pivot == ""
	if noPivot && len(blockers) == 4 {
		pivot, blockers = blockers[0], blockers[1:]
	}
	w.set(sheetLineups, c+1, row, mark(noPivot))
	w.set(sheetLineups, c+6, row, pivot)
	for i, b := range blockers[:min(len(blockers), 3)] {
		w.set(sheetLineups, c+10+4*i, row, b)
	}
	if starPassed {
		w.set(sheetLineups, c+1, row+1, "X")
		w.set(sheetLineups, c+6, row+1, jammer)
		for i, b := range blockers[:min(len(blockers), 3)] {
			w.set(sheetLineups, c+10+4*i, row+1, b)
		}
	}
}

func fillPenalties(w *writer, d service.StatsbookData) {
	limit := d.Rules.FoulOutLimit
	fillTeamPenalties(w, 0, d.Teams.Home, limit, d.Game.SkaterPenalties(engine.Home), d.Game.TeamRoster(engine.Home))
	fillTeamPenalties(w, 1, d.Teams.Away, limit, d.Game.SkaterPenalties(engine.Away), d.Game.TeamRoster(engine.Away))
}

func fillTeamPenalties(w *writer, teamIdx int, team service.TeamInfo, foulOutLimit int, penalties []engine.PenaltyRecord, roster []engine.Skater) {
	rowOf := rosterPenaltyRowMap(team.Roster)
	count := map[string]int{}
	expulsions := map[string]engine.JamID{}
	for _, p := range penalties {
		row, ok := rowOf[p.SkaterID]
		if !ok || p.Jam.Period < 1 || p.Jam.Period > 2 {
			continue
		}
		count[p.SkaterID]++
		n := count[p.SkaterID]
		if foulOutLimit > 0 && n == foulOutLimit {
			writeFOEXP(w, teamIdx, row, p.Jam, "FO")
		}
		if p.Code == "EXP" {
			expulsions[p.SkaterID] = p.Jam
		}
		if n <= maxPenaltyNumber {
			col := n + 15*teamIdx + 28*(p.Jam.Period-1)
			w.set(sheetPenalties, col, row, p.Code)
			w.set(sheetPenalties, col, row+1, p.Jam.Number)
		}
	}
	for id, jam := range expulsions {
		writeFOEXP(w, teamIdx, rowOf[id], jam, "EXP")
	}
	for _, skater := range roster {
		row, ok := rowOf[skater.ID]
		if !ok || !skater.Expelled {
			continue
		}
		if _, explicit := expulsions[skater.ID]; explicit {
			continue
		}
		writeFOEXP(w, teamIdx, row, skater.ExpelledJam, expulsionCode(skater, penalties))
	}
}

func writeFOEXP(w *writer, teamIdx, row int, jam engine.JamID, code string) {
	if jam.Period > 2 {
		return
	}
	// Older snapshots can identify an expulsion without its jam.
	col := 10 + 15*teamIdx + 28*(max(1, jam.Period)-1)
	w.set(sheetPenalties, col, row, code)
	if jam.Number > 0 {
		w.set(sheetPenalties, col, row+1, jam.Number)
	}
}

func expulsionCode(skater engine.Skater, penalties []engine.PenaltyRecord) string {
	// Removal does not identify a specific penalty. Use a code only if the recorded penalties agree.
	var code string
	for _, p := range penalties {
		if p.SkaterID != skater.ID || p.Jam != skater.ExpelledJam || p.Code == "" || p.Code == "?" {
			continue
		}
		if code != "" && code != p.Code {
			return "EXP"
		}
		code = p.Code
	}
	if code == "" {
		return "EXP"
	}
	return code
}

func rosterPenaltyRowMap(src []service.RosterSkater) map[string]int {
	roster := sortedRoster(src)
	rowOf := make(map[string]int, min(len(roster), maxRosterRows))
	for j, sk := range roster[:min(len(roster), maxRosterRows)] {
		rowOf[sk.ID] = 4 + 2*j
	}
	return rowOf
}

func fillPenaltyBox(w *writer, d service.StatsbookData, numbers [2]map[string]string) {
	atMs := d.Game.LastCommandMs()
	jams := d.Game.JamIDs()
	used := [2][2]int{}
	for _, t := range d.Game.BoxTrips(atMs) {
		teamIdx, team := 0, d.Teams.Home
		if t.Team == engine.Away {
			teamIdx, team = 1, d.Teams.Away
		}
		jam := boxTripSheetJam(t, jams)
		if jam.Period < 1 || jam.Period > 2 {
			continue
		}
		p := jam.Period - 1
		if used[p][teamIdx] >= maxBoxRowsPerPeriod {
			continue
		}
		row := boxPeriodFirstRow[p] + used[p][teamIdx]
		used[p][teamIdx]++
		fillPenaltyBoxRow(w, 17*teamIdx, row, jam, t, team, numbers[teamIdx], d.Rules.PenaltyStandingCueMs, atMs)
	}
}

func fillPenaltyBoxRow(w *writer, base, row int, jam engine.JamID, t engine.BoxTrip, team service.TeamInfo, nums map[string]string, cueMs, atMs int64) {
	teamLabel := team.ColorHex
	if teamLabel == "" {
		teamLabel = team.Name
	}
	w.set(sheetPenaltyBox, base, row, jam.Period)
	w.set(sheetPenaltyBox, base+1, row, max(1, jam.Number))
	w.set(sheetPenaltyBox, base+2, row, mark(t.StartedBetweenJams))
	w.set(sheetPenaltyBox, base+3, row, teamLabel)
	w.set(sheetPenaltyBox, base+4, row, boxSkaterNumber(t, nums))
	w.set(sheetPenaltyBox, base+5, row, boxPositionCode(t.Role))
	// Anchor a separate elapsed stopwatch at each seating because BoxTrips store service time only.
	w.set(sheetPenaltyBox, base+6, row, "0:00")
	served := t.DurationMs - t.RemainingMs(atMs)
	standAt := max(int64(0), t.DurationMs-cueMs)
	if cueMs > 0 && served >= standAt && served > 0 {
		w.set(sheetPenaltyBox, base+7, row, formatBoxClock(standAt))
	}
	if t.Ended {
		w.set(sheetPenaltyBox, base+8, row, formatBoxClock(served))
	} else {
		w.set(sheetPenaltyBox, base+9, row, formatBoxClock(served))
	}
}

// Per the WFTDA StatsBook Manual, a skater seated between jams is logged under the upcoming jam with Btwn Jams marked X.
func boxTripSheetJam(t engine.BoxTrip, jams []engine.JamID) engine.JamID {
	if !t.StartedBetweenJams {
		if t.StartedInJam.Period > 0 {
			return t.StartedInJam
		}
		return engine.JamID{Period: 1, Number: 1}
	}
	if t.StartedInJam.Period == 0 {
		if len(jams) > 0 {
			return jams[0]
		}
		return engine.JamID{Period: 1, Number: 1}
	}
	if idx := slices.Index(jams, t.StartedInJam); idx >= 0 && idx+1 < len(jams) {
		return jams[idx+1]
	}
	return engine.JamID{Period: t.StartedInJam.Period, Number: t.StartedInJam.Number + 1}
}

func boxSkaterNumber(t engine.BoxTrip, nums map[string]string) string {
	num := nums[t.SkaterID]
	if t.SubstitutedBy == "" {
		return num
	}
	sub := nums[t.SubstitutedBy]
	if num != "" && sub != "" && sub != num {
		return num + "/" + sub
	}
	if num != "" {
		return num
	}
	return sub
}

func boxPositionCode(role engine.SkaterRole) string {
	switch role {
	case engine.RoleJammer:
		return "J"
	case engine.RolePivot:
		return "P"
	default:
		return "B"
	}
}

func formatBoxClock(ms int64) string {
	sec := ms / 1000
	if ms%1000 > 0 {
		sec++
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
