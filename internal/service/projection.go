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

type skaterKey struct{ team, skater string }

type penaltyKey struct {
	team string
	id   int
}

// projection is every relational row the engine state implies. ApplyCommand diffs the state before and after a command,
// so jam-ending, undo, and box-settling side effects reach every table, and unchanged rows are never rewritten.
type projection struct {
	clocks    []store.Clock
	jams      map[store.JamKey]store.JamScore
	trips     map[store.JamKey][]store.ScoringTrip
	fieldings map[store.JamKey][]store.Fielding
	boxTrips  map[string]store.BoxTrip
	skaters   map[skaterKey]store.Skater
	penalties map[penaltyKey]store.Penalty
}

func clockRow(kind string, c engine.ClockAnchor) store.Clock {
	return store.Clock{Type: kind, Running: c.Running, BaseMs: c.BaseMs, StartedAtServerMs: c.StartedAtServerMs, MaxMs: c.MaxMs, CountDown: c.CountDown}
}

// project evaluates box timers at atMs, the instant the state was committed, so before/after diffs see the same settlement the stored rows did.
func project(game *engine.Game, atMs int64) projection {
	st := game.State()
	p := projection{
		clocks: []store.Clock{
			clockRow("period", st.PeriodClock), clockRow("jam", st.JamClock), clockRow("lineup", st.LineupClock), clockRow("timeout", st.TimeoutClock),
		},
		jams: map[store.JamKey]store.JamScore{}, trips: map[store.JamKey][]store.ScoringTrip{}, fieldings: map[store.JamKey][]store.Fielding{},
		boxTrips: map[string]store.BoxTrip{}, skaters: map[skaterKey]store.Skater{}, penalties: map[penaltyKey]store.Penalty{},
	}
	for _, jam := range game.JamIDs() {
		for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
			key := store.JamKey{Period: jam.Period, Jam: jam.Number, TeamID: teamID(side)}
			if score, ok := game.TeamJamScore(jam, side); ok {
				p.jams[key] = store.JamScore{
					Lead: score.Lead, Lost: score.Lost, Calloff: score.Calloff, Injury: score.Injury,
					NoInitial: !score.ImmediateScoring && len(score.Trips) <= 1, StarPassTrip: score.StarPassTrip,
					FirstTrip: score.FirstTrip, ImmediateScoring: score.ImmediateScoring,
				}
				trips := make([]store.ScoringTrip, len(score.Trips))
				for i, t := range score.Trips {
					trips[i] = store.ScoringTrip{
						TripNo: i + 1, BeforeStarPass: t.BeforeStarPass, AfterStarPass: t.AfterStarPass,
						AfterSP: score.StarPassTrip > 0 && i+1 >= score.StarPassTrip,
					}
				}
				p.trips[key] = trips
			}
			if jammer, pivot, blockers, ok := game.JamLineup(jam, side); ok {
				fieldings := []store.Fielding{{Position: "jammer", SkaterID: jammer}}
				if pivot != "" {
					fieldings = append(fieldings, store.Fielding{Position: "pivot", SkaterID: pivot})
				}
				for i, b := range blockers {
					fieldings = append(fieldings, store.Fielding{Position: "blocker" + strconv.Itoa(i+1), SkaterID: b})
				}
				p.fieldings[key] = fieldings
			}
		}
	}
	for _, trip := range game.BoxTrips(atMs) {
		codes, _ := json.Marshal(trip.PenaltyCodes)
		row := store.BoxTrip{
			ID: strconv.Itoa(int(trip.ID)), TeamID: teamID(trip.Team), SkaterID: trip.SkaterID, Role: string(trip.Role),
			IsCurrent: !trip.Ended, ClockRunning: trip.Served.Running && !trip.TimingStopped, BaseMs: trip.DurationMs - trip.Served.BaseMs,
			StartedAtServerMs: trip.Served.StartedAtServerMs, Penalties: trip.Penalties, PenaltyCodesJSON: string(codes),
			DurationMs: trip.DurationMs, ShortenedToMs: trip.ShortenedToMs, TimingStopped: trip.TimingStopped, InQueue: trip.InQueue,
			Standing: trip.Standing, RemovedFromPlay: trip.RemovedFromPlay, StandingBesideBox: trip.StandingBesideBox,
			SubstitutedBy: trip.SubstitutedBy, StartedInPeriod: trip.StartedInJam.Period, StartedInJam: trip.StartedInJam.Number,
			StartedBetweenJams: trip.StartedBetweenJams, EndedInPeriod: trip.EndedInJam.Period, EndedInJam: trip.EndedInJam.Number,
			EndedBetweenJams: trip.EndedBetweenJams,
		}
		p.boxTrips[row.ID] = row
	}
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		team := teamID(side)
		for _, sk := range game.TeamRoster(side) {
			p.skaters[skaterKey{team, sk.ID}] = store.Skater{
				TeamID: team, SkaterID: sk.ID, Number: sk.Number, Name: sk.Name, Captain: sk.Captain, Alternate: sk.Alternate,
				FouledOut: sk.FouledOut, Expelled: sk.Expelled, SafetyRemoved: sk.SafetyRemoved, InjurySitOut: sk.InjurySitOut,
				PeriodInjuries: sk.PeriodInjuries, RemovedPeriod: sk.RemovedPeriod,
			}
		}
		for _, pen := range game.SkaterPenalties(side) {
			row := store.Penalty{
				TeamID: team, PenaltyID: int(pen.ID), SkaterID: pen.SkaterID, Code: pen.Code, Period: pen.Jam.Period, Jam: pen.Jam.Number,
				Role: string(pen.Role), CaptainServed: pen.CaptainServed,
			}
			if pen.BoxTripID != 0 {
				row.BoxTripID = strconv.Itoa(int(pen.BoxTripID))
			}
			p.penalties[penaltyKey{team, row.PenaltyID}] = row
		}
	}
	return p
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

func writeProjection(ctx context.Context, tx store.Tx, boutID string, before, after projection) error {
	if !slices.Equal(before.clocks, after.clocks) {
		if err := tx.UpsertClocks(ctx, boutID, after.clocks); err != nil {
			return err
		}
	}
	for _, k := range keys(before.jams, after.jams) {
		old, had := before.jams[k]
		cur, has := after.jams[k]
		var err error
		switch {
		case !has:
			err = tx.DeleteJamScore(ctx, boutID, k)
		case !had || old != cur:
			err = tx.UpsertJamScore(ctx, boutID, k, cur)
		}
		if err != nil {
			return err
		}
	}
	for _, k := range keys(before.trips, after.trips) {
		if !slices.Equal(before.trips[k], after.trips[k]) {
			if err := tx.ReplaceScoringTrips(ctx, boutID, k, after.trips[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range keys(before.fieldings, after.fieldings) {
		if !slices.Equal(before.fieldings[k], after.fieldings[k]) {
			if err := tx.ReplaceFieldings(ctx, boutID, k, after.fieldings[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range keys(before.boxTrips, after.boxTrips) {
		old, had := before.boxTrips[k]
		cur, has := after.boxTrips[k]
		var err error
		switch {
		case !has:
			err = tx.DeleteBoxTrip(ctx, boutID, k)
		case !had || old != cur:
			err = tx.UpsertBoxTrip(ctx, boutID, cur)
		}
		if err != nil {
			return err
		}
	}
	for _, k := range keys(before.skaters, after.skaters) {
		old, had := before.skaters[k]
		cur, has := after.skaters[k]
		var err error
		switch {
		case !has:
			err = tx.DeleteSkater(ctx, boutID, k.team, k.skater)
		case !had || old != cur:
			err = tx.UpsertSkater(ctx, boutID, cur)
		}
		if err != nil {
			return err
		}
	}
	for _, k := range keys(before.penalties, after.penalties) {
		old, had := before.penalties[k]
		cur, has := after.penalties[k]
		var err error
		switch {
		case !has:
			err = tx.DeletePenalty(ctx, boutID, k.team, k.id)
		case !had || old != cur:
			err = tx.UpsertPenalty(ctx, boutID, cur)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
