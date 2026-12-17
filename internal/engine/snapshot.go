package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

const snapshotVersion = 1

var ErrInvalidSnapshot = errors.New("engine snapshot is malformed or incompatible")

func (g *Game) LastCommandMs() int64 {
	return g.lastCommandMs
}

type gameSnapshot struct {
	Version                   int                          `json:"version"`
	State                     GameState                    `json:"state"`
	LastCommandMs             int64                        `json:"last_command_ms,omitempty"`
	LastJamEndedAtMs          int64                        `json:"last_jam_ended_at_ms,omitempty"`
	TimeoutEndedAtMs          int64                        `json:"timeout_ended_at_ms,omitempty"`
	OvertimeLineupStartedAtMs int64                        `json:"overtime_lineup_started_at_ms,omitempty"`
	ShortPeriodAtJamEnd       bool                         `json:"short_period_at_jam_end,omitempty"`
	PeriodEndDeclined         bool                         `json:"period_end_declined,omitempty"`
	PeriodStatus              periodStatus                 `json:"period_status,omitempty"`
	LineupElapsedMs           int64                        `json:"lineup_elapsed_ms,omitempty"`
	JamScores                 []jamScoreSnapshot           `json:"jam_scores,omitempty"`
	TeamPoints                [2]int                       `json:"team_points"`
	PreviousJamID             JamID                        `json:"previous_jam_id,omitzero"`
	BoxTrips                  []boxTripSnapshot            `json:"box_trips,omitempty"`
	Rosters                   [2][]skaterSnapshot          `json:"rosters"`
	Unrostered                [2]map[string]unrosteredSnap `json:"unrostered,omitzero"`
	Lineups                   []lineupSnapshot             `json:"lineups,omitempty"`
	Penalties                 [2][]PenaltyRecord           `json:"penalties"`
	NextPenaltyID             int                          `json:"next_penalty_id,omitempty"`
	Undo                      clockUndoSnapshot            `json:"undo"`
}

type clockAnchorSnapshot struct {
	Running           bool  `json:"running,omitempty"`
	BaseMs            int64 `json:"base_ms,omitempty"`
	StartedAtServerMs int64 `json:"started_at_server_ms,omitempty"`
	MaxMs             int64 `json:"max_ms,omitempty"`
	CountDown         bool  `json:"count_down,omitempty"`
}

func encodeClockAnchor(c ClockAnchor) clockAnchorSnapshot {
	return clockAnchorSnapshot{
		Running:           c.Running,
		BaseMs:            c.BaseMs,
		StartedAtServerMs: c.StartedAtServerMs,
		MaxMs:             c.MaxMs,
		CountDown:         c.CountDown,
	}
}

func decodeClockAnchor(c clockAnchorSnapshot) ClockAnchor {
	return ClockAnchor{
		Running:           c.Running,
		BaseMs:            c.BaseMs,
		StartedAtServerMs: c.StartedAtServerMs,
		MaxMs:             c.MaxMs,
		CountDown:         c.CountDown,
	}
}

type jamScoreSnapshot struct {
	ID       JamID           `json:"id"`
	Teams    [2]TeamJamScore `json:"teams"`
	Overtime bool            `json:"overtime,omitempty"`
}

type lineupSnapshot struct {
	Jam   JamID        `json:"jam"`
	Teams [2]jamLineup `json:"teams"`
}

type boxTripSnapshot struct {
	ID                 BoxTripID           `json:"id,omitempty"`
	Team               TeamSide            `json:"team,omitempty"`
	SkaterID           string              `json:"skater_id,omitempty"`
	Role               SkaterRole          `json:"role,omitempty"`
	Penalties          int                 `json:"penalties,omitempty"`
	PenaltyCodes       []string            `json:"penalty_codes,omitempty"`
	DurationMs         int64               `json:"duration_ms,omitempty"`
	ShortenedToMs      int64               `json:"shortened_to_ms,omitempty"`
	Served             clockAnchorSnapshot `json:"served,omitzero"`
	TimingStopped      bool                `json:"timing_stopped,omitempty"`
	InQueue            bool                `json:"in_queue,omitempty"`
	Standing           bool                `json:"standing,omitempty"`
	RemovedFromPlay    bool                `json:"removed_from_play,omitempty"`
	StandingBesideBox  bool                `json:"standing_beside_box,omitempty"`
	SubstitutedBy      string              `json:"substituted_by,omitempty"`
	Ended              bool                `json:"ended,omitempty"`
	StartedInJam       JamID               `json:"started_in_jam,omitzero"`
	StartedBetweenJams bool                `json:"started_between_jams,omitempty"`
	EndedInJam         JamID               `json:"ended_in_jam,omitzero"`
	EndedBetweenJams   bool                `json:"ended_between_jams,omitempty"`
	EndedAtExpiry      bool                `json:"ended_at_expiry,omitempty"`
	ManualStop         bool                `json:"manual_stop,omitempty"`
	StandingViolation  bool                `json:"standing_violation,omitempty"`
	StandingOverride   bool                `json:"standing_override,omitempty"`
	ForcedSeat         bool                `json:"forced_seat,omitempty"`
	Shortened          bool                `json:"shortened,omitempty"`
	WaivedMs           int64               `json:"waived_ms,omitempty"`
	ExtraWaivedMs      int64               `json:"extra_waived_ms,omitempty"`
	EndedBySwap        bool                `json:"ended_by_swap,omitempty"`
}

type skaterSnapshot struct {
	ID                string `json:"id"`
	Number            string `json:"number,omitempty"`
	Name              string `json:"name,omitempty"`
	Captain           bool   `json:"captain,omitempty"`
	Alternate         bool   `json:"alternate,omitempty"`
	FouledOut         bool   `json:"fouled_out,omitempty"`
	Expelled          bool   `json:"expelled,omitempty"`
	ExpelledJam       JamID  `json:"expelled_jam,omitzero"`
	SafetyRemoved     bool   `json:"safety_removed,omitempty"`
	InjurySitOut      int    `json:"injury_sit_out,omitempty"`
	PeriodInjuries    int    `json:"period_injuries,omitempty"`
	RemovedPeriod     int    `json:"removed_period,omitempty"`
	InjuryRecordedJam JamID  `json:"injury_recorded_jam,omitzero"`
}

type unrosteredSnap struct {
	FouledOut         bool  `json:"fouled_out,omitempty"`
	Expelled          bool  `json:"expelled,omitempty"`
	ExpelledJam       JamID `json:"expelled_jam,omitzero"`
	SafetyRemoved     bool  `json:"safety_removed,omitempty"`
	InjurySitOut      int   `json:"injury_sit_out,omitempty"`
	PeriodInjuries    int   `json:"period_injuries,omitempty"`
	RemovedPeriod     int   `json:"removed_period,omitempty"`
	InjuryRecordedJam JamID `json:"injury_recorded_jam,omitzero"`
}

type undoEntrySnapshot struct {
	Transition                Transition                   `json:"transition,omitempty"`
	State                     GameState                    `json:"state,omitzero"`
	LastJamEndedAtMs          int64                        `json:"last_jam_ended_at_ms,omitempty"`
	TimeoutEndedAtMs          int64                        `json:"timeout_ended_at_ms,omitempty"`
	OvertimeLineupStartedAtMs int64                        `json:"overtime_lineup_started_at_ms,omitempty"`
	ShortPeriodAtJamEnd       bool                         `json:"short_period_at_jam_end,omitempty"`
	PeriodEndDeclined         bool                         `json:"period_end_declined,omitempty"`
	PeriodStatus              periodStatus                 `json:"period_status,omitempty"`
	LineupElapsedMs           int64                        `json:"lineup_elapsed_ms,omitempty"`
	PreviousJamID             JamID                        `json:"previous_jam_id,omitzero"`
	JamCount                  int                          `json:"jam_count,omitempty"`
	BoxTrips                  []boxTripSnapshot            `json:"box_trips,omitempty"`
	Rosters                   [2][]skaterSnapshot          `json:"rosters,omitzero"`
	Unrostered                [2]map[string]unrosteredSnap `json:"unrostered,omitzero"`
}

type clockUndoSnapshot struct {
	Ring [clockUndoDepth]undoEntrySnapshot `json:"ring"`
	Head int                               `json:"head"`
	Size int                               `json:"size"`
}

func (g *Game) MarshalSnapshot() ([]byte, error) {
	if g == nil {
		return nil, ErrInvalidSnapshot
	}
	snap := gameSnapshot{
		Version:                   snapshotVersion,
		State:                     g.state,
		LastCommandMs:             g.lastCommandMs,
		LastJamEndedAtMs:          g.lastJamEndedAtMs,
		TimeoutEndedAtMs:          g.timeoutEndedAtMs,
		OvertimeLineupStartedAtMs: g.overtimeLineupStartedAtMs,
		ShortPeriodAtJamEnd:       g.shortPeriodAtJamEnd,
		PeriodEndDeclined:         g.periodEndDeclined,
		PeriodStatus:              g.periodStatus,
		LineupElapsedMs:           g.lineupElapsedMs,
		JamScores:                 g.encodeJamScores(),
		TeamPoints:                g.teamPoints,
		PreviousJamID:             g.previousJamID,
		BoxTrips:                  encodeBoxTrips(g.boxTrips),
		Rosters:                   encodeRosters(g.rosters),
		Unrostered:                encodeUnrostered(g.unrostered),
		Lineups:                   g.encodeLineups(),
		Penalties:                 [2][]PenaltyRecord{slices.Clone(g.penalties[0]), slices.Clone(g.penalties[1])},
		NextPenaltyID:             g.nextPenaltyID,
		Undo:                      g.encodeUndoRing(),
	}
	return json.Marshal(snap)
}

func (g *Game) encodeJamScores() []jamScoreSnapshot {
	if len(g.jamOrder) == 0 {
		return nil
	}
	out := make([]jamScoreSnapshot, 0, len(g.jamOrder))
	for _, id := range g.jamOrder {
		js, ok := g.jamScores[id]
		if !ok {
			continue
		}
		var teams [2]TeamJamScore
		for i := range js.teams {
			teams[i] = js.teams[i].clone()
		}
		out = append(out, jamScoreSnapshot{
			ID:       id,
			Teams:    teams,
			Overtime: js.overtime,
		})
	}
	return out
}

func (g *Game) encodeLineups() []lineupSnapshot {
	if len(g.lineups) == 0 {
		return nil
	}
	out := make([]lineupSnapshot, 0, len(g.lineups))
	for id, pair := range g.lineups {
		var cloned [2]jamLineup
		for i := range pair {
			cloned[i] = jamLineup{
				JammerID:   pair[i].JammerID,
				PivotID:    pair[i].PivotID,
				BlockerIDs: slices.Clone(pair[i].BlockerIDs),
			}
		}
		out = append(out, lineupSnapshot{Jam: id, Teams: cloned})
	}
	slices.SortFunc(out, func(a, b lineupSnapshot) int {
		if c := cmp.Compare(a.Jam.Period, b.Jam.Period); c != 0 {
			return c
		}
		return cmp.Compare(a.Jam.Number, b.Jam.Number)
	})
	return out
}

func (g *Game) encodeUndoRing() clockUndoSnapshot {
	out := clockUndoSnapshot{Head: g.undo.head, Size: g.undo.size}
	for i := range g.undo.ring {
		entry := g.undo.ring[i]
		out.Ring[i] = undoEntrySnapshot{
			Transition:                entry.transition,
			State:                     entry.state,
			LastJamEndedAtMs:          entry.lastJamEndedAtMs,
			TimeoutEndedAtMs:          entry.timeoutEndedAtMs,
			OvertimeLineupStartedAtMs: entry.overtimeLineupStartedAtMs,
			ShortPeriodAtJamEnd:       entry.shortPeriodAtJamEnd,
			PeriodEndDeclined:         entry.periodEndDeclined,
			PeriodStatus:              entry.periodStatus,
			LineupElapsedMs:           entry.lineupElapsedMs,
			PreviousJamID:             entry.previousJamID,
			JamCount:                  entry.jamCount,
			BoxTrips:                  encodeUndoBoxTrips(entry.boxTrips),
			Rosters:                   encodeUndoRosters(entry.rosters),
			Unrostered:                encodeUndoUnrostered(entry.unrostered),
		}
	}
	return out
}

func UnmarshalSnapshot(rules Ruleset, data []byte) (*Game, error) {
	g, err := NewGame(rules)
	if err != nil {
		return nil, err
	}
	var snap gameSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if !validSnapshotHeader(snap) {
		return nil, ErrInvalidSnapshot
	}

	g.state = snap.State
	g.lastCommandMs = snap.LastCommandMs
	g.lastJamEndedAtMs = snap.LastJamEndedAtMs
	g.timeoutEndedAtMs = snap.TimeoutEndedAtMs
	g.overtimeLineupStartedAtMs = snap.OvertimeLineupStartedAtMs
	g.shortPeriodAtJamEnd = snap.ShortPeriodAtJamEnd
	g.periodEndDeclined = snap.PeriodEndDeclined
	g.periodStatus = snap.PeriodStatus
	g.lineupElapsedMs = snap.LineupElapsedMs
	g.teamPoints = snap.TeamPoints
	g.previousJamID = snap.PreviousJamID
	g.boxTrips = decodeBoxTrips(snap.BoxTrips)
	g.rosters = decodeRosters(snap.Rosters)
	g.unrostered = decodeUnrostered(snap.Unrostered)
	g.penalties = [2][]PenaltyRecord{slices.Clone(snap.Penalties[0]), slices.Clone(snap.Penalties[1])}
	g.nextPenaltyID = snap.NextPenaltyID

	g.decodeJamScores(snap.JamScores)
	g.decodeLineups(snap.Lineups)
	if err := g.decodeUndoRing(snap.Undo); err != nil {
		return nil, err
	}
	return g, nil
}

func validSnapshotHeader(snap gameSnapshot) bool {
	if snap.Version != snapshotVersion {
		return false
	}
	if snap.Undo.Head < 0 || snap.Undo.Head >= clockUndoDepth || snap.Undo.Size < 0 || snap.Undo.Size > clockUndoDepth {
		return false
	}
	return snap.PeriodStatus <= periodEndedByOfficials
}

func (g *Game) decodeJamScores(src []jamScoreSnapshot) {
	g.jamScores = make(map[JamID]*jamScore, len(src))
	g.jamOrder = make([]JamID, 0, len(src))
	for _, js := range src {
		var teams [2]TeamJamScore
		for i := range js.Teams {
			teams[i] = js.Teams[i].clone()
		}
		g.jamScores[js.ID] = &jamScore{
			teams:    teams,
			overtime: js.Overtime,
		}
		g.jamOrder = append(g.jamOrder, js.ID)
	}
}

func (g *Game) decodeLineups(src []lineupSnapshot) {
	if len(src) == 0 {
		return
	}
	g.lineups = make(map[JamID][2]jamLineup, len(src))
	for _, l := range src {
		var pair [2]jamLineup
		for i := range l.Teams {
			pair[i] = jamLineup{
				JammerID:   l.Teams[i].JammerID,
				PivotID:    l.Teams[i].PivotID,
				BlockerIDs: slices.Clone(l.Teams[i].BlockerIDs),
			}
		}
		g.lineups[l.Jam] = pair
	}
}

func (g *Game) decodeUndoRing(src clockUndoSnapshot) error {
	g.undo.head = src.Head
	g.undo.size = src.Size
	for i := range g.undo.ring {
		entry := src.Ring[i]
		if entry.JamCount < 0 || entry.JamCount > len(g.jamOrder) {
			return ErrInvalidSnapshot
		}
		g.undo.ring[i] = undoSnapshot{
			transition:                entry.Transition,
			state:                     entry.State,
			lastJamEndedAtMs:          entry.LastJamEndedAtMs,
			timeoutEndedAtMs:          entry.TimeoutEndedAtMs,
			overtimeLineupStartedAtMs: entry.OvertimeLineupStartedAtMs,
			shortPeriodAtJamEnd:       entry.ShortPeriodAtJamEnd,
			periodEndDeclined:         entry.PeriodEndDeclined,
			periodStatus:              entry.PeriodStatus,
			lineupElapsedMs:           entry.LineupElapsedMs,
			previousJamID:             entry.PreviousJamID,
			jamCount:                  entry.JamCount,
			boxTrips:                  decodeBoxTrips(entry.BoxTrips),
			rosters:                   decodeRosters(entry.Rosters),
			unrostered:                decodeUnrostered(entry.Unrostered),
		}
	}
	return nil
}

func encodeUndoBoxTrips(src []BoxTrip) []boxTripSnapshot {
	if len(src) == 0 {
		return nil
	}
	// ClockUndo reads only length, Ended, Served, queue placement, and shortening deltas from saved trips; keeping Ended+Served on ended trips preserves compatibility with older binaries during rolling deploys.
	out := make([]boxTripSnapshot, len(src))
	for i, t := range src {
		if t.Ended {
			out[i] = boxTripSnapshot{
				Ended:  true,
				Served: encodeClockAnchor(t.Served),
			}
			continue
		}
		out[i] = boxTripSnapshot{
			Served:            encodeClockAnchor(t.Served),
			InQueue:           t.InQueue,
			StandingBesideBox: t.StandingBesideBox,
			Shortened:         t.shortened,
			ShortenedToMs:     t.ShortenedToMs,
			WaivedMs:          t.waivedMs,
			ExtraWaivedMs:     t.extraWaivedMs,
		}
	}
	return out
}

func encodeBoxTrips(src []BoxTrip) []boxTripSnapshot {
	if src == nil {
		return nil
	}
	out := make([]boxTripSnapshot, len(src))
	for i, t := range src {
		out[i] = boxTripSnapshot{
			ID:                 t.ID,
			Team:               t.Team,
			SkaterID:           t.SkaterID,
			Role:               t.Role,
			Penalties:          t.Penalties,
			PenaltyCodes:       slices.Clone(t.PenaltyCodes),
			DurationMs:         t.DurationMs,
			ShortenedToMs:      t.ShortenedToMs,
			Served:             encodeClockAnchor(t.Served),
			TimingStopped:      t.TimingStopped,
			InQueue:            t.InQueue,
			Standing:           t.Standing,
			RemovedFromPlay:    t.RemovedFromPlay,
			StandingBesideBox:  t.StandingBesideBox,
			SubstitutedBy:      t.SubstitutedBy,
			Ended:              t.Ended,
			StartedInJam:       t.StartedInJam,
			StartedBetweenJams: t.StartedBetweenJams,
			EndedInJam:         t.EndedInJam,
			EndedBetweenJams:   t.EndedBetweenJams,
			EndedAtExpiry:      t.EndedAtExpiry,
			ManualStop:         t.manualStop,
			StandingViolation:  t.standingViolation,
			StandingOverride:   t.standingOverride, ForcedSeat: t.forcedSeat,
			Shortened:     t.shortened,
			WaivedMs:      t.waivedMs,
			ExtraWaivedMs: t.extraWaivedMs,
			EndedBySwap:   t.endedBySwap,
		}
	}
	return out
}

func decodeBoxTrips(src []boxTripSnapshot) []BoxTrip {
	if src == nil {
		return nil
	}
	out := make([]BoxTrip, len(src))
	for i, t := range src {
		out[i] = BoxTrip{
			ID:                 t.ID,
			Team:               t.Team,
			SkaterID:           t.SkaterID,
			Role:               t.Role,
			Penalties:          t.Penalties,
			PenaltyCodes:       slices.Clone(t.PenaltyCodes),
			DurationMs:         t.DurationMs,
			ShortenedToMs:      t.ShortenedToMs,
			Served:             decodeClockAnchor(t.Served),
			TimingStopped:      t.TimingStopped,
			InQueue:            t.InQueue,
			Standing:           t.Standing,
			RemovedFromPlay:    t.RemovedFromPlay,
			StandingBesideBox:  t.StandingBesideBox,
			SubstitutedBy:      t.SubstitutedBy,
			Ended:              t.Ended,
			StartedInJam:       t.StartedInJam,
			StartedBetweenJams: t.StartedBetweenJams,
			EndedInJam:         t.EndedInJam,
			EndedBetweenJams:   t.EndedBetweenJams,
			EndedAtExpiry:      t.EndedAtExpiry,
			manualStop:         t.ManualStop,
			standingViolation:  t.StandingViolation,
			standingOverride:   t.StandingOverride, forcedSeat: t.ForcedSeat,
			shortened:     t.Shortened,
			waivedMs:      t.WaivedMs,
			extraWaivedMs: t.ExtraWaivedMs,
			endedBySwap:   t.EndedBySwap,
		}
	}
	return out
}

func hasInjuryState(sitOut, periodInjuries, removedPeriod int, recordedJam JamID) bool {
	return sitOut != 0 || periodInjuries != 0 || removedPeriod != 0 || recordedJam != (JamID{})
}

func encodeUndoRosters(src [2][]Skater) [2][]skaterSnapshot {
	var out [2][]skaterSnapshot
	// ClockUndo restores only skater injury counters and resets skaters omitted from the undo snapshot to zero.
	for team := range src {
		for _, s := range src[team] {
			if !hasInjuryState(s.InjurySitOut, s.PeriodInjuries, s.RemovedPeriod, s.injuryRecordedJam) {
				continue
			}
			out[team] = append(out[team], skaterSnapshot{
				ID:                s.ID,
				InjurySitOut:      s.InjurySitOut,
				PeriodInjuries:    s.PeriodInjuries,
				RemovedPeriod:     s.RemovedPeriod,
				InjuryRecordedJam: s.injuryRecordedJam,
			})
		}
	}
	return out
}

func encodeUndoUnrostered(src [2]map[string]unrosteredStatus) [2]map[string]unrosteredSnap {
	var out [2]map[string]unrosteredSnap
	for team := range src {
		for id, st := range src[team] {
			if !hasInjuryState(st.InjurySitOut, st.PeriodInjuries, st.RemovedPeriod, st.injuryRecordedJam) {
				continue
			}
			if out[team] == nil {
				out[team] = make(map[string]unrosteredSnap)
			}
			out[team][id] = unrosteredSnap{
				InjurySitOut:      st.InjurySitOut,
				PeriodInjuries:    st.PeriodInjuries,
				RemovedPeriod:     st.RemovedPeriod,
				InjuryRecordedJam: st.injuryRecordedJam,
			}
		}
	}
	return out
}

func encodeRosters(src [2][]Skater) [2][]skaterSnapshot {
	var out [2][]skaterSnapshot
	for team := range src {
		if src[team] == nil {
			continue
		}
		out[team] = make([]skaterSnapshot, len(src[team]))
		for i, s := range src[team] {
			out[team][i] = skaterSnapshot{
				ID:                s.ID,
				Number:            s.Number,
				Name:              s.Name,
				Captain:           s.Captain,
				Alternate:         s.Alternate,
				FouledOut:         s.FouledOut,
				Expelled:          s.Expelled,
				ExpelledJam:       s.ExpelledJam,
				SafetyRemoved:     s.SafetyRemoved,
				InjurySitOut:      s.InjurySitOut,
				PeriodInjuries:    s.PeriodInjuries,
				RemovedPeriod:     s.RemovedPeriod,
				InjuryRecordedJam: s.injuryRecordedJam,
			}
		}
	}
	return out
}

func decodeRosters(src [2][]skaterSnapshot) [2][]Skater {
	var out [2][]Skater
	for team := range src {
		if src[team] == nil {
			continue
		}
		out[team] = make([]Skater, len(src[team]))
		for i, s := range src[team] {
			out[team][i] = Skater{
				ID:                s.ID,
				Number:            s.Number,
				Name:              s.Name,
				Captain:           s.Captain,
				Alternate:         s.Alternate,
				FouledOut:         s.FouledOut,
				Expelled:          s.Expelled,
				ExpelledJam:       s.ExpelledJam,
				SafetyRemoved:     s.SafetyRemoved,
				InjurySitOut:      s.InjurySitOut,
				PeriodInjuries:    s.PeriodInjuries,
				RemovedPeriod:     s.RemovedPeriod,
				injuryRecordedJam: s.InjuryRecordedJam,
			}
		}
	}
	return out
}

func encodeUnrostered(src [2]map[string]unrosteredStatus) [2]map[string]unrosteredSnap {
	var out [2]map[string]unrosteredSnap
	for team := range src {
		if len(src[team]) == 0 {
			continue
		}
		out[team] = make(map[string]unrosteredSnap, len(src[team]))
		for id, st := range src[team] {
			out[team][id] = unrosteredSnap{
				FouledOut:         st.FouledOut,
				Expelled:          st.Expelled,
				ExpelledJam:       st.ExpelledJam,
				SafetyRemoved:     st.SafetyRemoved,
				InjurySitOut:      st.InjurySitOut,
				PeriodInjuries:    st.PeriodInjuries,
				RemovedPeriod:     st.RemovedPeriod,
				InjuryRecordedJam: st.injuryRecordedJam,
			}
		}
	}
	return out
}

func decodeUnrostered(src [2]map[string]unrosteredSnap) [2]map[string]unrosteredStatus {
	var out [2]map[string]unrosteredStatus
	for team := range src {
		if src[team] == nil {
			continue
		}
		out[team] = make(map[string]unrosteredStatus, len(src[team]))
		for id, st := range src[team] {
			out[team][id] = unrosteredStatus{
				FouledOut:         st.FouledOut,
				Expelled:          st.Expelled,
				ExpelledJam:       st.ExpelledJam,
				SafetyRemoved:     st.SafetyRemoved,
				InjurySitOut:      st.InjurySitOut,
				PeriodInjuries:    st.PeriodInjuries,
				RemovedPeriod:     st.RemovedPeriod,
				injuryRecordedJam: st.InjuryRecordedJam,
			}
		}
	}
	return out
}
