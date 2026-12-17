package contracts

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"jamline/internal/service"
)

func TestHNSOReviewsExceptionsAtDecisionTime(t *testing.T) {
	clock := newTestClock()
	b := auditBackend(t, clock)
	o := b.newOwner(t)
	handle := "reviewer-" + randomID() + "@league"
	var renamed service.User
	o.into(o.do(http.MethodPut, "/api/auth/username", nil, map[string]string{"username": handle}), &renamed)
	bout := o.newBout(t)
	h := o.hnsoToken(t, bout)
	sk := o.claim(t, bout, "sk1", "pad", "Bea")
	base := "/api/bouts/" + bout.ID
	path := base + "/audit"
	if o.get(path).status != 401 || o.do(http.MethodGet, path, bearer(sk), nil).status != 403 {
		t.Fatal("station or anonymous audit access")
	}
	send := func(c service.Command) service.CommandResult { return b.command(t, h, bout.ID, c) }
	send(service.Command{Type: "start_jam"})
	send(service.Command{Type: "end_jam"})
	clock.advance(45 * time.Second)
	if !send(service.Command{Type: "start_jam"}).State.JamStartLate {
		t.Fatal("late start not serialized")
	}
	id := o.skater(o.home, "7")
	send(service.Command{Type: "remove_skater_from_play", Team: "home", SkaterID: id, Reason: "safety"})
	send(service.Command{Type: "set_jam_lineup", Team: "home", Period: 1, Jam: 2, Lineup: &service.Lineup{Blockers: []string{id, "a", "b", "c", "d", "e"}}})
	box := send(service.Command{Type: "start_box_trip", Team: "home", SkaterID: "a", Penalties: 1})
	send(service.Command{Type: "set_box_trip_role", BoxTripID: box.BoxTripID, Role: "jammer"})
	send(service.Command{Type: "substitute_box_trip", BoxTripID: box.BoxTripID, SkaterID: id})
	send(service.Command{Type: "end_box_trip", BoxTripID: box.BoxTripID})
	send(service.Command{Type: "restore_skater_to_play", Team: "home", SkaterID: id})
	b.command(t, sk, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 2, Trip: 1})
	b.command(t, sk, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 2, Trip: 2, Points: service.TripPoints{BeforeStarPass: 6}})
	p := send(service.Command{Type: "record_penalty", Period: 1, Jam: 2, Team: "home", SkaterID: id, Code: "B"})
	send(service.Command{Type: "edit_penalty", PenaltyID: p.PenaltyID, Period: 1, Jam: 2, Team: "home", SkaterID: id, Code: "X"})
	send(service.Command{Type: "remove_penalty", PenaltyID: p.PenaltyID})
	send(service.Command{Type: "end_jam"})
	send(service.Command{Type: "clock_undo"})
	send(service.Command{Type: "end_jam"})
	for _, kind := range []string{"start_team_timeout", "start_official_review"} {
		for range 4 {
			send(service.Command{Type: kind, Team: "home"})
			send(service.Command{Type: "end_timeout"})
		}
	}
	if r := o.post(base+"/finalize", map[string]bool{"force": true}); r.status != 200 {
		t.Fatalf("finalize: %s", r.raw)
	}
	read := func(q string) service.ActivityPage {
		var page service.ActivityPage
		o.into(o.do(http.MethodGet, path+q, bearer(h), nil), &page)
		return page
	}
	first := read("?domain=penalty&period=1&jam=2&limit=1&exceptions=true")
	if len(first.Events) != 1 || first.Next == 0 || first.Events[0].Previous.Code != "B" {
		t.Fatalf("edit: %+v", first)
	}
	next := read("?domain=penalty&after=" + strconv.FormatInt(first.Next, 10))
	if len(next.Events) != 1 || next.Events[0].Previous.Code != "X" || next.Events[0].PenaltyID != p.PenaltyID {
		t.Fatalf("delete: %+v", next)
	}
	if got := read("?actor=Bea&exceptions=true"); len(got.Events) != 1 || got.Events[0].Domain != "score" {
		t.Fatalf("actor: %+v", got)
	}
	assertFinalizedExceptions(t, read("?exceptions=true"), handle, clock.Now().UnixMilli())
}

func assertFinalizedExceptions(t *testing.T, page service.ActivityPage, handle string, finalizedAt int64) {
	t.Helper()
	if len(page.Events) == 0 {
		t.Fatal("no audit exceptions after finalization")
	}
	var flags []string
	for _, e := range page.Events {
		flags = append(flags, e.Exceptions...)
	}
	for _, want := range []string{"late_jam_start", "no_timeouts_left", "no_reviews_left", "ineligible_fielded", "ineligible_substitute", "early_box_release", "box_override", "mid_jam_sub", "above_trip_limit", "early_finalization", "clock_undo", "edit_penalty", "remove_penalty", "remove_skater_from_play", "restore_skater_to_play"} {
		if !slices.Contains(flags, want) {
			t.Errorf("missing %s: %v", want, flags)
		}
	}
	if final := page.Events[len(page.Events)-1]; final.Type != "finalize_bout" || final.ActorName != handle || final.ActorUserID == "" || final.ActorRole != "hnso" || final.CreatedAtMs < finalizedAt {
		t.Fatalf("final event: %+v", final)
	}
}

func TestActivityDistinguishesRoutineCommandsFromOverrides(t *testing.T) {
	b := auditBackend(t, newTestClock())
	o := b.newOwner(t)
	bout := o.newBout(t)
	h := o.hnsoToken(t, bout)
	want := make(map[string][]string)
	send := func(c service.Command, flags ...string) service.CommandResult {
		t.Helper()
		result := b.command(t, h, bout.ID, c)
		want[result.EventID] = flags
		return result
	}
	send(service.Command{Type: "start_jam"})
	lineup := func(l service.Lineup, flags ...string) {
		t.Helper()
		send(service.Command{Type: "set_jam_lineup", Team: "home", Period: 1, Jam: 1, Lineup: &l}, flags...)
	}
	lineup(service.Lineup{})
	lineup(service.Lineup{Pivot: "p"}, "unusual_lineup")
	lineup(service.Lineup{Jammer: "j", Pivot: "p", Blockers: []string{"a", "b", "c", "d"}}, "unusual_lineup")
	lineup(service.Lineup{Jammer: "j", Pivot: "p", Blockers: []string{"a", "b", "c"}})
	box := send(service.Command{Type: "start_box_trip", Team: "home", SkaterID: "a", Penalties: 1})
	pause := service.Command{Type: "set_box_trip_timing_stopped", BoxTripID: box.BoxTripID, Value: new(true)}
	resume := service.Command{Type: pause.Type, BoxTripID: box.BoxTripID, Value: new(false)}
	send(pause)
	send(resume)
	send(service.Command{Type: "set_box_trip_standing", BoxTripID: box.BoxTripID, Value: new(true)})
	send(resume, "box_override")
	send(service.Command{Type: "advance_trip", Team: "home", Period: 1, Jam: 1, Trip: 1})
	send(service.Command{Type: "set_trip_score", Team: "home", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 1}})
	send(service.Command{Type: "end_jam"})
	send(service.Command{Type: "start_official_review", Team: "home"})
	convert := service.Command{Type: "use_official_review_as_timeout", Team: "home"}
	send(convert)
	send(service.Command{Type: "end_timeout"})
	send(convert, "no_reviews_left")
	send(service.Command{Type: "set_period_clock", RemainingMs: new(int64(0))}, "manual_clock_adjustment")
	send(service.Command{Type: "end_timeout"})
	send(service.Command{Type: "set_sudden_scoring", Value: new(true)}, "sudden_scoring_override")
	send(service.Command{Type: "start_overtime"}, "untied_overtime")

	var page service.ActivityPage
	o.into(o.do(http.MethodGet, "/api/bouts/"+bout.ID+"/audit", bearer(h), nil), &page)
	for _, e := range page.Events {
		flags, ok := want[e.EventID]
		if ok && !slices.Equal(e.Exceptions, flags) {
			t.Errorf("%s: got %v, want %v", e.Type, e.Exceptions, flags)
		}
		delete(want, e.EventID)
	}
	if len(want) != 0 {
		t.Fatalf("missing audit events: %v", want)
	}
}
