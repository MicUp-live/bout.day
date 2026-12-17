package service

import (
	"strconv"

	"jamline/internal/engine"
)

type Score struct {
	Home int `json:"home"`
	Away int `json:"away"`
}

type JamTeamState struct {
	Lead         bool         `json:"lead"`
	Lost         bool         `json:"lost"`
	Calloff      bool         `json:"calloff"`
	Injury       bool         `json:"injury"`
	StarPassTrip int          `json:"star_pass_trip"`
	FirstTrip    int          `json:"first_trip,omitempty"`
	Trips        []TripPoints `json:"trips"`
	Points       int          `json:"points"`
}

func jamTeamState(score engine.TeamJamScore) JamTeamState {
	jam := JamTeamState{
		Lead: score.DisplayLead(), Lost: score.Lost, Calloff: score.Calloff, Injury: score.Injury,
		StarPassTrip: score.StarPassTrip, FirstTrip: score.FirstTrip,
		Trips: make([]TripPoints, len(score.Trips)),
	}
	for i, trip := range score.Trips {
		jam.Trips[i] = TripPoints{BeforeStarPass: trip.BeforeStarPass, AfterStarPass: trip.AfterStarPass}
		jam.Points += trip.BeforeStarPass + trip.AfterStarPass
	}
	return jam
}

// BoxState anchors a seated skater's remaining time at AsOfServerMs; a running clock counts down from there.
type BoxState struct {
	BoxTripID         string `json:"box_trip_id"`
	SkaterID          string `json:"skater_id,omitempty"`
	Role              string `json:"role,omitempty"`
	Penalties         int    `json:"penalties"`
	RemainingMs       int64  `json:"remaining_ms"`
	Running           bool   `json:"running"`
	AsOfServerMs      int64  `json:"as_of_server_ms"`
	TimingStopped     bool   `json:"timing_stopped"`
	InQueue           bool   `json:"in_queue"`
	Standing          bool   `json:"standing"`
	StandingBesideBox bool   `json:"standing_beside_box"`
	SubstitutedBy     string `json:"substituted_by,omitempty"`
}

type TeamState struct {
	TimeoutsLeft     int            `json:"timeouts_left"`
	ReviewsLeft      int            `json:"reviews_left"`
	ReviewRetained   bool           `json:"review_retained"`
	ReviewRetainable bool           `json:"review_retainable"`
	Jam              *JamTeamState  `json:"jam,omitempty"`
	Box              []BoxState     `json:"box"`
	PenaltyCounts    map[string]int `json:"penalty_counts"`
	Ineligible       []string       `json:"ineligible_skater_ids"`
	ForfeitWarning   bool           `json:"forfeit_warning"`
}

type Teams struct {
	Home TeamState `json:"home"`
	Away TeamState `json:"away"`
}

type Snapshot struct {
	JamStartLate          bool               `json:"jam_start_late"`
	NoOpposingJammer      bool               `json:"no_opposing_jammer,omitempty"`
	InjuryReported        bool               `json:"injury_reported,omitempty"`
	Phase                 engine.GamePhase   `json:"phase"`
	Period                int                `json:"period"`
	Jam                   int                `json:"jam"`
	PeriodClock           engine.ClockAnchor `json:"period_clock"`
	JamClock              engine.ClockAnchor `json:"jam_clock"`
	LineupClock           engine.ClockAnchor `json:"lineup_clock"`
	TimeoutClock          engine.ClockAnchor `json:"timeout_clock"`
	IntermissionClock     engine.ClockAnchor `json:"intermission_clock"`
	TimeoutKind           engine.TimeoutKind `json:"timeout_kind"`
	TimeoutTeam           string             `json:"timeout_team,omitempty"`
	InOvertime            bool               `json:"in_overtime"`
	InSuddenScoring       bool               `json:"in_sudden_scoring"`
	SuddenScoringOverride bool               `json:"sudden_scoring_override,omitempty"`
	Score                 Score              `json:"score"`
	Teams                 Teams              `json:"teams"`
	Ruleset               engine.Ruleset     `json:"ruleset"`
}

func snapshot(game *engine.Game, atMs int64) Snapshot {
	st := game.State()
	score := game.Score()
	snap := Snapshot{
		JamStartLate:          st.JamStartLate,
		SuddenScoringOverride: st.SuddenScoringOverride,
		NoOpposingJammer:      st.NoOpposingJammer, InjuryReported: st.InjuryReported,
		Phase: st.Phase, Period: st.Period, Jam: st.Jam,
		PeriodClock: st.PeriodClock, JamClock: st.JamClock, LineupClock: st.LineupClock, TimeoutClock: st.TimeoutClock,
		IntermissionClock: st.IntermissionClock, TimeoutKind: st.TimeoutKind, InOvertime: st.InOvertime, InSuddenScoring: st.InSuddenScoring,
		Score:   Score{Home: score.Home, Away: score.Away},
		Teams:   Teams{Home: teamState(game, st, engine.Home), Away: teamState(game, st, engine.Away)},
		Ruleset: game.Rules(),
	}
	if st.TimeoutTeam != 0 {
		snap.TimeoutTeam = teamID(st.TimeoutTeam)
	}
	for _, trip := range game.BoxTrips(atMs) {
		if trip.Ended {
			continue
		}
		box := BoxState{
			BoxTripID: strconv.Itoa(int(trip.ID)), SkaterID: trip.SkaterID, Role: string(trip.Role), Penalties: trip.Penalties,
			RemainingMs: trip.RemainingMs(atMs), Running: trip.Served.Running && !trip.TimingStopped, AsOfServerMs: atMs,
			TimingStopped: trip.TimingStopped, InQueue: trip.InQueue, Standing: trip.Standing, StandingBesideBox: trip.StandingBesideBox,
			SubstitutedBy: trip.SubstitutedBy,
		}
		team := &snap.Teams.Home
		if trip.Team == engine.Away {
			team = &snap.Teams.Away
		}
		team.Box = append(team.Box, box)
	}
	return snap
}

func teamState(game *engine.Game, st engine.GameState, side engine.TeamSide) TeamState {
	t := st.Teams[side-engine.Home]
	ts := TeamState{
		TimeoutsLeft: t.TimeoutsLeft, ReviewsLeft: t.ReviewsLeft, ReviewRetained: t.ReviewRetained, ReviewRetainable: t.ReviewRetainable,
		Box: []BoxState{}, PenaltyCounts: map[string]int{}, Ineligible: []string{}, ForfeitWarning: game.ForfeitWarning(side),
	}
	if score, ok := game.TeamJamScore(engine.JamID{Period: st.Period, Number: st.Jam}, side); ok {
		jam := jamTeamState(score)
		ts.Jam = &jam
	}
	for _, p := range game.SkaterPenalties(side) {
		if p.SkaterID != "" {
			ts.PenaltyCounts[p.SkaterID]++
		}
	}
	for _, sk := range game.TeamRoster(side) {
		if !sk.Eligible(st.Period) {
			ts.Ineligible = append(ts.Ineligible, sk.ID)
		}
	}
	return ts
}

func itoa(n int) string { return strconv.Itoa(n) }
