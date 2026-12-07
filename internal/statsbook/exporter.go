// Package statsbook fills the WFTDA StatsBook workbook from a finalized bout. Cell addresses follow the February 2025
// WFTDA layout and CRG utils/StatsbookExporter.java at 48770a1; deltas from CRG are noted where they occur.
package statsbook

import (
	"bytes"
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

// TemplatePath is where the worker zip and local mode look for the blank WFTDA workbook.
const TemplatePath = "internal/statsbook/templates/statsbook-blank.xlsx"

var ErrNoTemplate = errors.New("blank WFTDA StatsBook template is missing; place it at " + TemplatePath)

// LoadTemplate reads the blank workbook from STATSBOOK_TEMPLATE, then from beside the binary, then from the cwd/repo path.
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
	return nil, ErrNoTemplate
}

const (
	jamRowsPerPeriod = 38
	maxRosterRows    = 20
	maxPenaltyNumber = 9
)

// periodFirstRow is the first jam row of each period on Score and Lineups (Excel rows 4 and 46).
var periodFirstRow = [2]int{4, 46}

var igrfRole = map[string]string{
	service.RoleSBO: "ScoreBoard Operator", service.RoleSK: "Scorekeeper", service.RoleSK1: "Scorekeeper", service.RoleSK2: "Scorekeeper",
	service.RolePLT1: "Penalty Lineup Tracker", service.RolePLT2: "Penalty Lineup Tracker",
	service.RolePT: "Penalty Tracker", service.RolePT1: "Penalty Tracker", service.RolePT2: "Penalty Tracker", service.RolePBT: "Penalty Box Timer",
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
	const s = "IGRF"
	w.set(s, 1, 3, d.Bout.Venue)
	w.set(s, 1, 5, d.Bout.Title)
	if day, err := time.Parse(time.DateOnly, d.Bout.EventDate); err == nil {
		w.set(s, 1, 7, day)
	}
	for i, t := range []service.TeamInfo{d.Teams.Home, d.Teams.Away} {
		col := 1 + 7*i
		w.set(s, col, 11, t.Name)
		w.set(s, col, 12, t.ColorHex)
		roster := slices.Clone(t.Roster)
		slices.SortFunc(roster, func(a, b service.RosterSkater) int { return strings.Compare(a.Number, b.Number) })
		for j, sk := range roster[:min(len(roster), maxRosterRows)] {
			w.set(s, col, 14+j, sk.Number)
			w.set(s, col+1, 14+j, sk.Name)
		}
	}
	// Section 4 starts at the Head NSO row (60); station officials follow in claim order with their WFTDA role names.
	row := 61
	for _, o := range d.Officials {
		if row > 79 {
			break
		}
		w.set(s, 0, row, igrfRole[o.Role])
		w.set(s, 2, row, o.Name)
		row++
	}
	// Sheet headers that CRG fills from its officials roster: scorekeepers, lineup trackers, penalty and box trackers.
	for _, row := range []int{1, 43} {
		w.set("Score", 11, row, first(append(names[service.RoleSK1], names[service.RoleSK]...)))
		w.set("Score", 30, row, first(append(names[service.RoleSK2], names[service.RoleSK]...)))
		w.set("Lineups", 15, row, first(names[service.RolePLT1]))
		w.set("Lineups", 41, row, first(names[service.RolePLT2]))
	}
	w.set("Penalties", 13, 1, first(append(names[service.RolePT1], names[service.RolePT]...)))
	w.set("Penalties", 41, 1, first(append(names[service.RolePT2], names[service.RolePT]...)))
	w.set("Penalty Box", 11, 1, first(names[service.RolePBT]))
	w.set("Penalty Box", 28, 1, first(names[service.RolePBT]))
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
			fillScoreTeamJam(w, 19*i, row, id.Number, scores[i], starPass, num(jammer), num(pivot))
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

// fillScoreTeamJam mirrors CRG fillScoreTeamJam: trip k lands in column base+5+k, points scored after the star pass go
// on the SP row, and trips past 10 collapse into one summed formula in the last trip column.
func fillScoreTeamJam(w *writer, base, row, jam int, s engine.TeamJamScore, jamHasSP bool, jammer, pivot string) {
	const sh = "Score"
	sp := row + 1
	w.set(sh, base, row, jam)
	w.set(sh, base+1, row, jammer)
	if jamHasSP {
		if s.StarPassTrip != 0 {
			w.set(sh, base, sp, "SP")
			w.set(sh, base+1, sp, pivot)
		} else {
			w.set(sh, base, sp, "SP*")
		}
	}
	w.set(sh, base+2, row, mark(s.Lost))
	w.set(sh, base+3, row, mark(s.Lead))
	w.set(sh, base+4, row, mark(s.Calloff))
	w.set(sh, base+5, row, mark(s.Injury))
	if len(s.Trips) <= 1 && !s.ImmediateScoring {
		w.set(sh, base+6, row, "X")
	}
	var overflow [2][]string
	for k := 2; k <= len(s.Trips); k++ {
		t := s.Trips[k-1]
		before, after := t.BeforeStarPass, t.AfterStarPass
		if s.StarPassTrip != 0 && k > s.StarPassTrip {
			before, after = 0, t.BeforeStarPass+t.AfterStarPass
		}
		col := base + 5 + k
		if k >= 10 {
			overflow[0] = append(overflow[0], strconv.Itoa(before))
			overflow[1] = append(overflow[1], strconv.Itoa(after))
			continue
		}
		if s.StarPassTrip == 0 || k < s.StarPassTrip || k == s.StarPassTrip {
			w.set(sh, col, row, before)
		}
		if s.StarPassTrip != 0 && k >= s.StarPassTrip {
			w.set(sh, col, sp, after)
		}
	}
	for i, parts := range overflow {
		if len(parts) > 0 {
			w.formula(sh, base+15, row+i, strings.Join(parts, "+"))
		}
	}
}

// fillLineupsTeamJam mirrors CRG fillLineupsTeamJam without box-trip symbols (JamLine tracks box trips on the Penalty
// Box sheet's source data, not per fielding). The jammer number itself comes from the Score sheet's formula.
func fillLineupsTeamJam(w *writer, c, row int, starPassed bool, jammer, pivot string, blockers []string) {
	const sh = "Lineups"
	noPivot := pivot == ""
	if noPivot && len(blockers) == 4 {
		pivot, blockers = blockers[0], blockers[1:]
	}
	w.set(sh, c+1, row, mark(noPivot))
	w.set(sh, c+6, row, pivot)
	for i, b := range blockers[:min(len(blockers), 3)] {
		w.set(sh, c+10+4*i, row, b)
	}
	if starPassed {
		w.set(sh, c+1, row+1, "X")
		w.set(sh, c+6, row+1, jammer)
		for i, b := range blockers[:min(len(blockers), 3)] {
			w.set(sh, c+10+4*i, row+1, b)
		}
	}
}

// fillPenalties mirrors CRG fillPenalties: one row pair per rostered skater in number order, the nth penalty in column n
// (period 2 shifted 28 columns, away 15), and a seventh-penalty foul-out repeated as FO in the FO/EXP column.
func fillPenalties(w *writer, d service.StatsbookData) {
	const sh = "Penalties"
	for i, side := range []engine.TeamSide{engine.Home, engine.Away} {
		team := d.Teams.Home
		if side == engine.Away {
			team = d.Teams.Away
		}
		roster := slices.Clone(team.Roster)
		slices.SortFunc(roster, func(a, b service.RosterSkater) int { return strings.Compare(a.Number, b.Number) })
		rowOf := map[string]int{}
		for j, sk := range roster[:min(len(roster), maxRosterRows)] {
			rowOf[sk.ID] = 4 + 2*j
		}
		count := map[string]int{}
		var foul []engine.PenaltyRecord
		for _, p := range d.Game.SkaterPenalties(side) {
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
			col := n + 15*i + 28*(p.Jam.Period-1)
			w.set(sh, col, row, p.Code)
			w.set(sh, col, row+1, p.Jam.Number)
		}
		for _, p := range foul {
			col := 10 + 15*i + 28*(p.Jam.Period-1)
			w.set(sh, col, rowOf[p.SkaterID], "FO")
			w.set(sh, col, rowOf[p.SkaterID]+1, p.Jam.Number)
		}
	}
}
