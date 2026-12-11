package service

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"jamline/internal/engine"
	"jamline/internal/store"
)

type jamTeamKey struct {
	jam  store.JamKey
	team string
}

// projection is every relational row the engine state implies. ApplyCommand diffs the state before and after a command,
// so jam-ending, undo, and box-settling side effects reach every table, and unchanged rows are never rewritten.
type projection struct {
	clocks    []store.Clock
	jams      map[store.JamKey]store.Jam
	jamTeams  map[jamTeamKey]store.JamTeam
	trips     map[jamTeamKey][]store.ScoringTrip
	fieldings map[jamTeamKey][]store.Fielding
	boxTrips  map[string]store.BoxTrip
	penalties map[string]store.Penalty
	timeouts  map[string]store.Timeout
}

func clockRow(kind string, c engine.ClockAnchor) store.Clock {
	return store.Clock{Type: kind, Running: c.Running, BaseMs: c.BaseMs, StartedAtServerMs: c.StartedAtServerMs, MaxMs: c.MaxMs, CountDown: c.CountDown}
}

type boxTripDetail struct {
	Role               string   `json:"role,omitempty"`
	Penalties          int      `json:"penalties"`
	PenaltyCodes       []string `json:"penalty_codes,omitempty"`
	DurationMs         int64    `json:"duration_ms"`
	ShortenedToMs      int64    `json:"shortened_to_ms,omitempty"`
	TimingStopped      bool     `json:"timing_stopped,omitempty"`
	InQueue            bool     `json:"in_queue,omitempty"`
	Standing           bool     `json:"standing,omitempty"`
	RemovedFromPlay    bool     `json:"removed_from_play,omitempty"`
	StandingBesideBox  bool     `json:"standing_beside_box,omitempty"`
	SubstitutedBy      string   `json:"substituted_by,omitempty"`
	StartedBetweenJams bool     `json:"started_between_jams,omitempty"`
	EndedInPeriod      int      `json:"ended_in_period,omitempty"`
	EndedBetweenJams   bool     `json:"ended_between_jams,omitempty"`
}

func teamIDForBout(bout store.Bout, side engine.TeamSide) string {
	if side == engine.Away {
		return bout.AwayTeamID
	}
	return bout.HomeTeamID
}

// project evaluates box timers at the last applied instant, so before/after diffs see the same settlement the stored rows did.
func (r *liveBout) project(bout store.Bout) projection {
	st := r.game.State()
	p := projection{
		clocks: []store.Clock{
			clockRow("period", st.PeriodClock), clockRow("jam", st.JamClock), clockRow("lineup", st.LineupClock), clockRow("timeout", st.TimeoutClock),
		},
		jams: map[store.JamKey]store.Jam{}, jamTeams: map[jamTeamKey]store.JamTeam{}, trips: map[jamTeamKey][]store.ScoringTrip{},
		fieldings: map[jamTeamKey][]store.Fielding{}, boxTrips: map[string]store.BoxTrip{}, penalties: map[string]store.Penalty{},
		timeouts: map[string]store.Timeout{},
	}
	if st.Phase == engine.PhaseBetweenPeriods {
		p.clocks = append(p.clocks, clockRow("intermission", st.IntermissionClock))
	}
	projectJams(r.game, bout, st, &p)
	served := projectBoxTrips(r.game, bout, r.atMs, &p)
	projectPenalties(r.game, bout, served, &p)
	for _, to := range r.timeouts {
		p.timeouts[to.ID] = to
	}
	return p
}

func projectJams(game *engine.Game, bout store.Bout, st engine.GameState, p *projection) {
	for _, jam := range game.JamIDs() {
		jk := store.JamKey{Period: jam.Period, Jam: jam.Number}
		row := store.Jam{}
		for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
			key := jamTeamKey{jk, teamIDForBout(bout, side)}
			if score, ok := game.TeamJamScore(jam, side); ok {
				row.CallOff = row.CallOff || score.Calloff
				p.jamTeams[key], p.trips[key] = projectTeamJamScore(score)
			}
			if fieldings, ok := projectJamFieldings(game, jam, side); ok {
				p.fieldings[key] = fieldings
			}
		}
		p.jams[jk] = row
	}
	if cur := (store.JamKey{Period: st.Period, Jam: st.Jam}); st.InjuryContinuationUpcoming {
		if row, ok := p.jams[cur]; ok {
			row.InjuryContinuation = true
			p.jams[cur] = row
		}
	}
}

func projectTeamJamScore(score engine.TeamJamScore) (store.JamTeam, []store.ScoringTrip) {
	jt := store.JamTeam{
		Lead: score.Lead, LostLead: score.Lost, StarPass: score.StarPassTrip > 0, CallOff: score.Calloff, Injury: score.Injury,
		NoInitial: !score.ImmediateScoring && len(score.Trips) <= 1,
	}
	trips := make([]store.ScoringTrip, len(score.Trips))
	for i, t := range score.Trips {
		trips[i] = store.ScoringTrip{TripNo: i + 1, Points: t.BeforeStarPass + t.AfterStarPass, AfterSP: score.StarPassTrip > 0 && i+1 >= score.StarPassTrip}
		jt.JamPoints += trips[i].Points
	}
	return jt, trips
}

func projectJamFieldings(game *engine.Game, jam engine.JamID, side engine.TeamSide) ([]store.Fielding, bool) {
	jammer, pivot, blockers, ok := game.JamLineup(jam, side)
	if !ok {
		return nil, false
	}
	fieldings := []store.Fielding{{Position: "jammer", SkaterID: jammer}}
	if pivot != "" {
		fieldings = append(fieldings, store.Fielding{Position: "pivot", SkaterID: pivot})
	}
	for i, b := range blockers {
		fieldings = append(fieldings, store.Fielding{Position: "blocker" + strconv.Itoa(i+1), SkaterID: b})
	}
	return fieldings, true
}

func projectBoxTrips(game *engine.Game, bout store.Bout, atMs int64, p *projection) map[engine.BoxTripID]bool {
	served := map[engine.BoxTripID]bool{}
	for _, trip := range game.BoxTrips(atMs) {
		served[trip.ID] = trip.Ended
		detail, _ := json.Marshal(boxTripDetail{
			Role: string(trip.Role), Penalties: trip.Penalties, PenaltyCodes: trip.PenaltyCodes, DurationMs: trip.DurationMs,
			ShortenedToMs: trip.ShortenedToMs, TimingStopped: trip.TimingStopped, InQueue: trip.InQueue, Standing: trip.Standing,
			RemovedFromPlay: trip.RemovedFromPlay, StandingBesideBox: trip.StandingBesideBox, SubstitutedBy: trip.SubstitutedBy,
			StartedBetweenJams: trip.StartedBetweenJams, EndedInPeriod: trip.EndedInJam.Period, EndedBetweenJams: trip.EndedBetweenJams,
		})
		row := store.BoxTrip{
			ID: strconv.Itoa(int(trip.ID)), Period: trip.StartedInJam.Period, StartJam: trip.StartedInJam.Number, EndJam: trip.EndedInJam.Number,
			TeamID: teamIDForBout(bout, trip.Team), SkaterID: trip.SkaterID, IsCurrent: !trip.Ended, ClockRunning: trip.Served.Running && !trip.TimingStopped,
			BaseMs: trip.DurationMs - trip.Served.BaseMs, StartedAtServerMs: trip.Served.StartedAtServerMs, DetailJSON: string(detail),
		}
		p.boxTrips[row.ID] = row
	}
	return served
}

func projectPenalties(game *engine.Game, bout store.Bout, served map[engine.BoxTripID]bool, p *projection) {
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		removed := map[string]bool{}
		for _, sk := range game.TeamRoster(side) {
			removed[sk.ID] = sk.FouledOut || sk.Expelled
		}
		pens := game.SkaterPenalties(side)
		last := map[string]string{}
		for _, pen := range pens {
			last[pen.SkaterID] = strconv.Itoa(int(pen.ID))
		}
		for _, pen := range pens {
			id := strconv.Itoa(int(pen.ID))
			p.penalties[id] = store.Penalty{
				ID: id, Period: pen.Jam.Period, Jam: pen.Jam.Number, TeamID: teamIDForBout(bout, side), SkaterID: pen.SkaterID, Code: pen.Code,
				Served: pen.BoxTripID != 0 && served[pen.BoxTripID], FoExp: removed[pen.SkaterID] && last[pen.SkaterID] == id,
			}
		}
	}
}

func keys[K comparable, V any](a, b map[K]V) []K {
	seen := map[K]bool{}
	for k := range maps.Keys(a) {
		seen[k] = true
	}
	for k := range maps.Keys(b) {
		seen[k] = true
	}
	return slices.Collect(maps.Keys(seen))
}

func diff[K comparable, V comparable](a, b map[K]V, del func(K) error, put func(K, V) error) error {
	for _, k := range keys(a, b) {
		old, had := a[k]
		cur, has := b[k]
		var err error
		switch {
		case !has:
			err = del(k)
		case !had || old != cur:
			err = put(k, cur)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func writeProjection(ctx context.Context, tx store.Tx, boutID string, before, after projection) error {
	if !slices.Equal(before.clocks, after.clocks) {
		if err := tx.UpsertClocks(ctx, boutID, after.clocks); err != nil {
			return err
		}
	}
	if err := diff(before.jams, after.jams,
		func(k store.JamKey) error { return tx.DeleteJam(ctx, boutID, k) },
		func(k store.JamKey, v store.Jam) error { return tx.UpsertJam(ctx, boutID, k, v) }); err != nil {
		return err
	}
	if err := diff(before.jamTeams, after.jamTeams,
		func(k jamTeamKey) error { return tx.DeleteJamTeam(ctx, boutID, k.jam, k.team) },
		func(k jamTeamKey, v store.JamTeam) error { return tx.UpsertJamTeam(ctx, boutID, k.jam, k.team, v) }); err != nil {
		return err
	}
	for _, k := range keys(before.trips, after.trips) {
		if !slices.Equal(before.trips[k], after.trips[k]) {
			if err := tx.ReplaceScoringTrips(ctx, boutID, k.jam, k.team, after.trips[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range keys(before.fieldings, after.fieldings) {
		if !slices.Equal(before.fieldings[k], after.fieldings[k]) {
			if err := tx.ReplaceFieldings(ctx, boutID, k.jam, k.team, after.fieldings[k]); err != nil {
				return err
			}
		}
	}
	if err := diff(before.boxTrips, after.boxTrips,
		func(k string) error { return tx.DeleteBoxTrip(ctx, boutID, k) },
		func(_ string, v store.BoxTrip) error { return tx.UpsertBoxTrip(ctx, boutID, v) }); err != nil {
		return err
	}
	if err := diff(before.penalties, after.penalties,
		func(k string) error { return tx.DeletePenalty(ctx, boutID, k) },
		func(_ string, v store.Penalty) error { return tx.UpsertPenalty(ctx, boutID, v) }); err != nil {
		return err
	}
	return diff(before.timeouts, after.timeouts,
		func(k string) error { return tx.DeleteTimeout(ctx, boutID, k) },
		func(_ string, v store.Timeout) error { return tx.UpsertTimeout(ctx, boutID, v) })
}
