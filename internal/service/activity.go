package service

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"jamline/internal/engine"
	"jamline/internal/store"
)

type Activity struct {
	AuditActor
	Period     int          `json:"period"`
	Jam        int          `json:"jam"`
	Exceptions []string     `json:"exceptions,omitempty"`
	PenaltyID  string       `json:"penalty_id,omitempty"`
	Previous   *PenaltyView `json:"previous_penalty,omitempty"`
	BoxTripID  string       `json:"box_trip_id,omitempty"`
}

type recordedCommand struct {
	Command
	Activity Activity `json:"activity"`
}

type ActivityEvent struct {
	raw json.RawMessage
	Activity
	EventID     string  `json:"event_id"`
	CreatedAtMs int64   `json:"created_at_ms"`
	Domain      string  `json:"domain"`
	Type        string  `json:"type"`
	Command     Command `json:"command"`
}

type ActivityPage struct {
	BoutID string          `json:"bout_id"`
	Events []ActivityEvent `json:"events"`
	Next   int64           `json:"next,omitempty"`
}

func (a *Activity) flag(flag string) {
	a.Exceptions = append(a.Exceptions, flag)
}

func activityBefore(g *engine.Game, c Command, claims Claims) Activity {
	st := g.State()
	a := Activity{AuditActor: auditActor(claims), Period: st.Period, Jam: st.Jam}
	if c.Period > 0 && c.Jam > 0 {
		a.Period, a.Jam = c.Period, c.Jam
	}
	side, _ := parseTeam(c.Team)
	switch permissions[c.Type].domain {
	case domainClock:
		a.clockFlags(st, g.Score(), c, side)
	case domainScore:
		if cap := g.Rules().MaxPointsPerTrip; cap > 0 && (c.Type == "set_trip_score" || c.Type == "correct_trip_score") && c.Points.BeforeStarPass+c.Points.AfterStarPass > cap {
			a.flag("above_trip_limit")
		}
	case domainLineup:
		if c.Type == "set_jam_lineup" && c.Lineup != nil {
			a.lineupFlags(g, c, side)
		}
	case domainBox:
		a.boxFlags(g, c)
	case domainPenalty:
		if c.Type != "record_penalty" {
			a.penaltyChange(g, c)
		}
	case domainNone:
		if c.Type == "remove_skater_from_play" || c.Type == "restore_skater_to_play" {
			a.flag(c.Type)
		}
	}
	return a
}

func (a *Activity) lineupFlags(g *engine.Game, c Command, side engine.TeamSide) {
	count := 0
	ineligible := false
	for _, id := range append([]string{c.Lineup.Jammer, c.Lineup.Pivot}, c.Lineup.Blockers...) {
		if id != "" {
			count++
			ineligible = ineligible || g.SkaterIneligible(side, id, c.Period)
		}
	}
	if count > 5 || (count > 0 && c.Lineup.Jammer == "") {
		a.flag("unusual_lineup")
	}
	if ineligible {
		a.flag("ineligible_fielded")
	}
}

func (a *Activity) clockFlags(st engine.GameState, score engine.BoutScore, c Command, side engine.TeamSide) {
	switch c.Type {
	case "start_overtime":
		if score.Home != score.Away {
			a.flag("untied_overtime")
		}
	case "set_sudden_scoring":
		a.flag("sudden_scoring_override")
	case "set_period_clock":
		a.flag("manual_clock_adjustment")
	case "clock_undo":
		a.flag(c.Type)
	case "start_team_timeout":
		if st.Teams[side-engine.Home].TimeoutsLeft == 0 {
			a.flag("no_timeouts_left")
		}
	case "start_official_review", "use_official_review_as_timeout":
		converting := c.Type == "use_official_review_as_timeout" && st.Phase == engine.PhaseOfficialTimeout &&
			st.TimeoutKind == engine.TimeoutOfficialReview && st.TimeoutTeam == side
		if !converting && st.Teams[side-engine.Home].ReviewsLeft == 0 {
			a.flag("no_reviews_left")
		}
	}
}

func (a *Activity) penaltyChange(g *engine.Game, c Command) {
	a.flag(c.Type)
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		for _, p := range g.SkaterPenalties(side) {
			if itoa(int(p.ID)) != c.PenaltyID {
				continue
			}
			a.Previous = &PenaltyView{PenaltyID: c.PenaltyID, Team: teamID(side), SkaterID: p.SkaterID, Code: p.Code, Period: p.Jam.Period, Jam: p.Jam.Number}
			if c.Type == "remove_penalty" {
				a.Period, a.Jam = p.Jam.Period, p.Jam.Number
			}
			return
		}
	}
}

func (a *Activity) boxFlags(g *engine.Game, c Command) {
	n, err := strconv.Atoi(c.BoxTripID)
	if err != nil {
		return
	}
	b, ok := g.BoxTrip(c.AtMs, engine.BoxTripID(n))
	if !ok {
		return
	}
	switch c.Type {
	case "substitute_box_trip":
		if g.State().Phase == engine.PhaseJam {
			a.flag("mid_jam_sub")
		}
		if g.SkaterIneligible(b.Team, c.SkaterID, a.Period) {
			a.flag("ineligible_substitute")
		}
	case "end_box_trip":
		if b.RemainingMs(c.AtMs) > 0 {
			a.flag("early_box_release")
		}
	case "set_box_trip_timing_stopped":
		if !boolArg(c.Value) && b.StandingViolation() {
			a.flag("box_override")
		}
	case "force_seat_box_trip", "set_box_trip_role", "remove_box_trip_penalty":
		a.flag("box_override")
	case "add_box_trip_penalty":
		if b.EndedAtExpiry {
			a.flag("box_override")
		}
	}
}

func (a *Activity) complete(st engine.GameState, c Command, ids createdIDs) {
	if c.Type == "start_jam" || c.Type == "start_additional_jam" {
		a.Period, a.Jam = st.Period, st.Jam
		if st.Phase == engine.PhaseJam && st.JamStartLate {
			a.flag("late_jam_start")
		}
	}
	if ids.penalty != 0 {
		a.PenaltyID = itoa(int(ids.penalty))
	}
	if ids.boxTrip != 0 {
		a.BoxTripID = itoa(int(ids.boxTrip))
	}
}

func readActivity(e store.Event) (ActivityEvent, error) {
	var r recordedCommand
	if err := json.Unmarshal([]byte(e.PayloadJSON), &r); err != nil {
		return ActivityEvent{}, err
	}
	if r.Activity.ActorRole == "" {
		r.Activity = Activity{AuditActor: AuditActor{ActorName: e.ActorName, ActorRole: e.ActorRole}, Period: r.Period, Jam: r.Jam}
	}
	domains := [...]string{domainNone: "bout", domainClock: "clock", domainScore: "score", domainLineup: "lineup", domainPenalty: "penalty", domainBox: "box"}
	return ActivityEvent{raw: json.RawMessage(e.PayloadJSON), Activity: r.Activity, Command: r.Command, Type: e.EventType, Domain: domains[permissions[e.EventType].domain], EventID: e.EventID, CreatedAtMs: e.CreatedAtMs}, nil
}

type activityFilter struct {
	domain, actor      string
	period, jam, limit int
	after              int64
	exceptions         bool
}

func parseActivityFilter(q url.Values) (activityFilter, error) {
	f := activityFilter{domain: q.Get("domain"), actor: q.Get("actor"), limit: 50, exceptions: q.Get("exceptions") == "true"}
	for k, p := range map[string]*int{"period": &f.period, "jam": &f.jam, "limit": &f.limit} {
		if q.Get(k) == "" {
			continue
		}
		n, err := strconv.Atoi(q.Get(k))
		if err != nil || n < 1 {
			return f, ErrInvalidInput
		}
		*p = n
	}
	if f.limit > 200 {
		return f, ErrInvalidInput
	}
	if q.Get("after") != "" {
		n, err := strconv.ParseInt(q.Get("after"), 10, 64)
		if err != nil || n < 0 || n == 1<<63-1 {
			return f, ErrInvalidInput
		}
		f.after = n
	}
	return f, nil
}

func (f activityFilter) matches(e ActivityEvent) bool {
	return (f.domain == "" || f.domain == e.Domain) && (f.period == 0 || f.period == e.Period) && (f.jam == 0 || f.jam == e.Jam) &&
		(!f.exceptions || len(e.Exceptions) > 0) && (f.actor == "" || f.actor == e.ActorUserID || strings.EqualFold(f.actor, e.ActorRole) || strings.EqualFold(f.actor, e.ActorName))
}

// Command timestamps increase strictly; private score rows share their command timestamp and are read separately.
func walkActivity(ctx context.Context, tx store.Tx, id string, after int64, visit func(ActivityEvent) bool) error {
	for {
		rows, err := tx.EventsSince(ctx, id, after+1, catchUpLimit)
		if err != nil {
			return err
		}
		for _, row := range rows {
			e, err := readActivity(row)
			if err != nil {
				return err
			}
			if !visit(e) {
				return nil
			}
			after = e.CreatedAtMs
		}
		if len(rows) < catchUpLimit {
			return nil
		}
	}
}

func (s *Service) boutActivity(ctx context.Context, token, id string, q url.Values) (ActivityPage, error) {
	f, err := parseActivityFilter(q)
	if err != nil {
		return ActivityPage{}, err
	}
	var page ActivityPage
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		claims, _, err := s.authorizeNSO(ctx, tx, token, id)
		if err != nil {
			return err
		}
		if claims.Role != RoleHNSO {
			return ErrRoleNotPermitted
		}
		page = ActivityPage{BoutID: id, Events: []ActivityEvent{}}
		return walkActivity(ctx, tx, id, f.after, func(e ActivityEvent) bool {
			if !f.matches(e) {
				return true
			}
			if len(page.Events) == f.limit {
				page.Next = page.Events[f.limit-1].CreatedAtMs
				return false
			}
			page.Events = append(page.Events, e)
			return true
		})
	})
	return page, err
}
