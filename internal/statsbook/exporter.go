// Package statsbook fills the WFTDA StatsBook workbook from a finalized bout. Cell addresses follow the February 2025
// WFTDA layout and CRG utils/StatsbookExporter.java at 48770a1; deltas from CRG are noted where they occur.
package statsbook

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"jamline/internal/engine"
	"jamline/internal/service"
)

//go:embed templates/statsbook-blank.xlsx
var embeddedTemplate []byte

// TemplatePath is where the worker zip and local mode look for an external blank WFTDA workbook override.
const TemplatePath = "internal/statsbook/templates/statsbook-blank.xlsx"

var ErrNoTemplate = errors.New("blank WFTDA StatsBook template is missing; place it at " + TemplatePath)

// LoadTemplate reads the blank workbook from STATSBOOK_TEMPLATE, then from beside the binary or repo path, falling back to the embedded WFTDA template.
func LoadTemplate() ([]byte, error) {
	paths := []string{os.Getenv("STATSBOOK_TEMPLATE")}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "statsbook-blank.xlsx"))
	}
	paths = append(paths, "statsbook-blank.xlsx", TemplatePath)
	for _, p := range paths {
		if p == "" {
			continue
		}
		if b, err := os.ReadFile(p); err == nil {
			return b, nil
		}
	}
	if len(embeddedTemplate) > 0 {
		return slices.Clone(embeddedTemplate), nil
	}
	return nil, ErrNoTemplate
}

const (
	jamRowsPerPeriod = 38
	maxRosterRows    = 20
	maxPenaltyNumber = 9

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
	f, err := excelize.OpenReader(bytes.NewReader(template))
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
	w.set(sheetPenaltyBox, 11, 1, first(names[service.RolePBT]))
	w.set(sheetPenaltyBox, 28, 1, first(names[service.RolePBT]))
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
			continue
		}
		col := ctx.base + 5 + k
		if preSP {
			w.set(sheetScore, col, ctx.row, before)
		}
		if postSP {
			w.set(sheetScore, col, ctx.row+1, after)
		}
	}
	if len(overflow[0]) > 0 {
		w.formula(sheetScore, ctx.base+15, ctx.row, strings.Join(overflow[0], "+"))
	}
	if ctx.jamHasSP && s.StarPassTrip != 0 && len(overflow[1]) > 0 {
		w.formula(sheetScore, ctx.base+15, ctx.row+1, strings.Join(overflow[1], "+"))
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

// fillPenalties mirrors CRG fillPenalties: one row pair per rostered skater in number order, the nth penalty in column n
// (period 2 shifted 28 columns, away 15), and a seventh-penalty foul-out repeated as FO in the FO/EXP column.
func fillPenalties(w *writer, d service.StatsbookData) {
	fillTeamPenalties(w, 0, d.Teams.Home, d.Game.SkaterPenalties(engine.Home))
	fillTeamPenalties(w, 1, d.Teams.Away, d.Game.SkaterPenalties(engine.Away))
}

func fillTeamPenalties(w *writer, teamIdx int, team service.TeamInfo, penalties []engine.PenaltyRecord) {
	rowOf := rosterPenaltyRowMap(team.Roster)
	count := map[string]int{}
	var foul []engine.PenaltyRecord
	for _, p := range penalties {
		row, ok := rowOf[p.SkaterID]
		if !ok || p.Jam.Period < 1 || p.Jam.Period > 2 {
			continue
		}
		count[p.SkaterID]++
		n := count[p.SkaterID]
		if n == 7 {
			foul = append(foul, p)
		}
		if n > maxPenaltyNumber {
			continue
		}
		col := n + 15*teamIdx + 28*(p.Jam.Period-1)
		w.set(sheetPenalties, col, row, p.Code)
		w.set(sheetPenalties, col, row+1, p.Jam.Number)
	}
	for _, p := range foul {
		col := 10 + 15*teamIdx + 28*(p.Jam.Period-1)
		w.set(sheetPenalties, col, rowOf[p.SkaterID], "FO")
		w.set(sheetPenalties, col, rowOf[p.SkaterID]+1, p.Jam.Number)
	}
}

func rosterPenaltyRowMap(src []service.RosterSkater) map[string]int {
	roster := sortedRoster(src)
	rowOf := make(map[string]int, min(len(roster), maxRosterRows))
	for j, sk := range roster[:min(len(roster), maxRosterRows)] {
		rowOf[sk.ID] = 4 + 2*j
	}
	return rowOf
}
