package contracts

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jamline/internal/engine"
	"jamline/internal/service"
	"jamline/internal/store/sqlite"
)

func auditBackend(t *testing.T, clock *testClock) *backend {
	t.Helper()
	repo, err := sqlite.Open(t.Context(), ":memory:")
	must(t, err)
	t.Cleanup(func() { must(t, repo.Close()) })
	b := &backend{pub: &recordingBroadcaster{}}
	b.svc, err = service.New(service.Config{
		Repo: repo, Broadcaster: b.pub, Now: clock.Now, TokenKey: []byte(randomID() + randomID() + randomID()),
	})
	must(t, err)
	b.api = httptest.NewTLSServer(service.NewHandler(b.svc, service.HandlerConfig{}))
	t.Cleanup(b.api.Close)
	return b
}

func TestScoreAuditRecordsExplicitZeroOverwritesWithoutReplayingCorrections(t *testing.T) {
	clock := newTestClock()
	b := auditBackend(t, clock)
	o := b.newOwner(t)
	bout := o.newBout(t)
	hnso := o.hnsoToken(t, bout)
	sk := o.claim(t, bout, "sk2", "tablet", "Bea")
	b.command(t, hnso, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, sk, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	set := service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 2}
	b.command(t, sk, bout.ID, set)
	set.EnteredAtMs = clock.Now().UnixMilli()
	clock.advance(time.Minute)
	set.Points = service.TripPoints{BeforeStarPass: 2, AfterStarPass: 1}
	path := "/api/bouts/" + bout.ID
	key := bearer(sk)
	var result service.CommandResult
	o.into(o.do(http.MethodPost, path+"/commands", key, set), &result)
	set.EnteredAtMs = clock.Now().UnixMilli()
	if r := o.do(http.MethodPost, path+"/commands", key, set); r.header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("retry wasn't replayed: %s", r.raw)
	}
	b.command(t, sk, bout.ID, set)
	correction := set
	correction.Type = "correct_trip_score"
	b.command(t, sk, bout.ID, correction)
	advance := service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 2, EnteredAtMs: set.EnteredAtMs}
	if r := o.do(http.MethodPost, path+"/commands", bearer(sk), advance); r.status != 400 {
		t.Fatalf("accepted entry time on advance: %d %s", r.status, r.raw)
	}
	advance.EnteredAtMs = 0
	b.command(t, sk, bout.ID, advance)
	b.command(t, sk, bout.ID, service.Command{Type: "remove_scoring_trip", Period: 1, Jam: 1, Trip: 3, EnteredAtMs: set.EnteredAtMs})
	b.command(t, sk, bout.ID, advance)
	set.Trip = 3
	set.Points = service.TripPoints{AfterStarPass: 4}
	b.command(t, sk, bout.ID, set)
	b.command(t, sk, bout.ID, service.Command{Type: "remove_scoring_trip", Period: 1, Jam: 1, Trip: 2})
	set.Trip = 2
	set.Points.AfterStarPass = 1
	b.command(t, sk, bout.ID, set)
	var audit service.ScoreAudit
	o.into(o.do(http.MethodGet, path+"/score-audit", bearer(hnso), nil), &audit)
	if audit.BoutID != bout.ID || len(audit.Entries) != 3 {
		t.Fatalf("initial scores and retries aren't corrections: %+v", audit)
	}
	first, removed, shifted := audit.Entries[0], audit.Entries[1], audit.Entries[2]
	if first.EventID != result.EventID || first.ActorRole != "sk2" || first.ActorName != "Bea" || first.Team != "away" ||
		first.Trip != 2 || first.BeforePoints != (service.TripPoints{}) || first.AfterPoints != (service.TripPoints{BeforeStarPass: 2, AfterStarPass: 1}) ||
		first.BeforeTotal != 0 || first.AfterTotal != 3 || !first.TimingUncertain || first.Late ||
		first.ReceivedAtMs != clock.Now().UnixMilli() || first.AppliedAtMs != result.AtMs || first.AppliedAtMs-first.EnteredAtMs != 60000 {
		t.Fatalf("zero overwrite or delayed timing lost: %+v", first)
	}
	if removed.Type != "remove_scoring_trip" || !removed.TimingUncertain || removed.BeforeTotal != 7 || removed.AfterTotal != 4 ||
		removed.BeforePoints != first.AfterPoints || removed.AfterPoints != (service.TripPoints{}) ||
		shifted.BeforePoints.AfterStarPass != 4 || shifted.AfterTotal != 1 || shifted.TimingUncertain {
		t.Fatalf("removed and renumbered trips: %+v", audit.Entries)
	}
}

func TestScoreAuditKeepsRemovalsThatRenumberTripsOrEraseExplicitZero(t *testing.T) {
	b := auditBackend(t, newTestClock())
	o := b.newOwner(t)
	bout := o.newBout(t)
	hnso := o.hnsoToken(t, bout)
	sk := o.claim(t, bout, "sk1", "tablet", "Bea")
	b.command(t, hnso, bout.ID, service.Command{Type: "start_jam"})
	for trip := 1; trip <= 2; trip++ {
		b.command(t, sk, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: trip})
	}
	b.command(t, sk, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 3})
	remove := service.Command{Type: "remove_scoring_trip", Period: 1, Jam: 1, Trip: 2}
	blank := b.command(t, sk, bout.ID, remove)
	zero := b.command(t, sk, bout.ID, remove)
	var audit service.ScoreAudit
	o.into(o.do(http.MethodGet, "/api/bouts/"+bout.ID+"/score-audit", bearer(hnso), nil), &audit)
	if len(audit.Entries) != 2 || audit.Entries[0].EventID != blank.EventID || audit.Entries[1].EventID != zero.EventID {
		t.Fatalf("missing scorecard changes: %+v", audit.Entries)
	}
}

func TestScoreAuditZeroSurvivesClockUndoButNotAnUndoneJamStart(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	g, err := engine.NewGame(rules)
	must(t, err)
	first := engine.JamID{Period: 1, Number: 1}
	must(t, g.StartJam(1_000))
	must(t, g.EndJam(2_000))
	must(t, g.SetTripScore(first, engine.Home, 1, engine.TripScore{}))
	card, _ := g.TeamJamScore(first, engine.Home)
	card.Scored[0] = false
	data, err := g.MarshalSnapshot()
	must(t, err)
	restored, err := engine.UnmarshalSnapshot(rules, data)
	must(t, err)
	must(t, restored.ClockUndo(3_000))
	if got, ok := restored.TeamJamScore(first, engine.Home); !ok || !got.TripScored(1) {
		t.Fatal("clock undo or a caller's scorecard mutation erased the entered zero")
	}
	must(t, restored.ClockUndo(4_000))
	must(t, restored.StartJam(5_000))
	if got, ok := restored.TeamJamScore(first, engine.Home); !ok || got.TripScored(1) {
		t.Fatal("restarted jam inherited an entry from the discarded scorecard")
	}
}

func TestScoreAuditFlagsFollowingJamAndLateThresholdButNeverOffsetsOfficialsPoints(t *testing.T) {
	// CRG TeamJamImplTests.testLateScoreChange applies offsets after the following jam; JamLine only flags those edits.
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 120_000
	rules.LateScoreCorrectionThresholdMs = 60_000
	g, err := engine.NewGame(rules)
	must(t, err)
	first := engine.JamID{Period: 1, Number: 1}
	second := engine.JamID{Period: 1, Number: 2}
	must(t, g.StartJam(1_000))
	must(t, g.AdvanceTrip(first, engine.Home, 1))
	must(t, g.SetTripScore(first, engine.Home, 2, engine.TripScore{BeforeStarPass: 2}))
	must(t, g.EndJam(40_000))
	must(t, g.StartJam(70_000))
	if g.LateScoreCorrection(first, 71_000) {
		t.Fatal("threshold does not apply in the first period")
	}
	must(t, g.EndJam(80_000))
	if !g.LateScoreCorrection(first, 80_000) || g.LateScoreCorrection(second, 80_000) {
		t.Fatal("only corrections to jam 1 are late after jam 2 ends")
	}
	for _, n := range []int{3, 0, 2} {
		must(t, g.CorrectTripScore(80_000, first, engine.Home, 2, engine.TripScore{BeforeStarPass: n}))
		if g.Score().Home != n {
			t.Fatalf("late correction offset officials' score: %+v", g.Score())
		}
	}
	must(t, g.EndPeriod(81_000))
	must(t, g.StartJam(90_000))
	if g.LateScoreCorrection(second, 150_000) || !g.LateScoreCorrection(second, 150_001) {
		t.Fatal("across periods, only strictly below the configured final-period threshold is late during the following jam")
	}
}

func TestScoreAuditNotesStayPrivateAndAppendAfterFinalization(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		clock := newTestClock()
		assertScoreAuditReview(t, auditBackend(t, clock), clock)
	})
	t.Run("dsql", func(t *testing.T) {
		clock := newTestClock()
		b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
		assertScoreAuditReview(t, b, clock)
	})
}

func assertScoreAuditReview(t *testing.T, b *backend, clock *testClock) {
	t.Helper()
	o, co := b.newOwner(t), b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", service.BoutInput{HomeTeamID: o.home.ID, AwayTeamID: o.away.ID, Title: "Private review",
		RulesetOverride: json.RawMessage(`{"periods":1,"period_duration_ms":120000,"late_score_correction_threshold_ms":60000}`)}), &bout)
	base := "/api/bouts/" + bout.ID
	path := base + "/score-audit"
	var added service.CoHNSOView
	o.into(o.post(base+"/co-hnsos", map[string]string{"email": co.email}), &added)
	handle := "reviewer-" + randomID() + "@league"
	var renamed service.User
	co.into(co.do(http.MethodPut, "/api/auth/username", nil, map[string]string{"username": handle}), &renamed)
	hnso, other := o.hnsoToken(t, bout), co.hnsoToken(t, bout)
	sk := o.claim(t, bout, "sk1", "tablet", "Bea")
	b.command(t, hnso, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, sk, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	clock.advance(30 * time.Second)
	b.command(t, hnso, bout.ID, service.Command{Type: "end_jam"})
	clock.advance(30 * time.Second)
	b.command(t, hnso, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(time.Second)
	result := b.command(t, sk, bout.ID, service.Command{Type: "correct_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 3}, EnteredAtMs: clock.Now().UnixMilli()})
	notes := path + "/" + result.EventID + "/notes"
	body := map[string]string{"note": "  private review note  "}
	assertAuditNoteRejections(t, o, path, notes, sk, other, body)
	auth := bearer(other)
	for _, replay := range []string{"", "true"} {
		if r := co.do(http.MethodPost, notes, auth, body); r.status != 201 || r.header.Get("Idempotency-Replayed") != replay {
			t.Fatalf("expected replay header %q: %d %v %s", replay, r.status, r.header, r.raw)
		}
	}
	assertAuditPrivacy(t, b, o, bout, sk, result.CreatedAtMs)
	export := base + "/audit/export?format="
	if o.get(export+"json").status != 401 || o.do(http.MethodGet, export+"csv", bearer(sk), nil).status != 403 {
		t.Fatal("audit download exposed")
	}
	assertTrail(t, o, export, hnso, 1, false)
	clock.advance(time.Minute)
	b.command(t, hnso, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post(base+"/finalize", map[string]string{}); r.status != 200 {
		t.Fatalf("finalize: %s", r.raw)
	}
	if r := o.do(http.MethodPost, notes, bearer(hnso), map[string]string{"note": "Reviewed"}); r.status != 201 {
		t.Fatalf("post-final note: %s", r.raw)
	}
	var audit service.ScoreAudit
	co.into(co.do(http.MethodGet, path, bearer(other), nil), &audit)
	if len(audit.Entries) != 1 || len(audit.Entries[0].Notes) != 2 {
		t.Fatalf("expected two notes on one correction: %+v", audit)
	}
	entry := audit.Entries[0]
	if entry.Period != 1 || entry.Jam != 1 || entry.ActionPhase != engine.PhaseJam || entry.ActionPeriod != 1 || entry.ActionJam != 2 ||
		entry.PeriodClockMs != 59_000 || !entry.Late || entry.Notes[0].ActorUserID != added.UserID ||
		entry.Notes[0].ActorName != renamed.Username || entry.Notes[1].ActorName != "Head NSO" ||
		entry.Notes[0].Note != "private review note" || entry.Notes[1].Note != "Reviewed" {
		t.Fatalf("review history changed: %+v", entry)
	}
	assertTrail(t, co, export, other, 2, true)
	if r := o.do(http.MethodDelete, base+"/co-hnsos/"+added.UserID, nil, nil); r.status != 200 {
		t.Fatalf("remove co-HNSO: %s", r.raw)
	}
	if co.do(http.MethodGet, export+"json", bearer(other), nil).status != 401 || co.do(http.MethodGet, path, bearer(other), nil).status != 401 || co.do(http.MethodPost, notes, auth, body).status != 401 {
		t.Fatal("removed co-HNSO retained review access")
	}
}

func assertTrail(t *testing.T, o *owner, path, token string, notes int, final bool) {
	t.Helper()
	var trail service.AuditTrail
	o.into(o.do(http.MethodGet, path+"json", bearer(token), nil), &trail)
	r := o.do(http.MethodGet, path+"csv", bearer(token), nil)
	rows, err := csv.NewReader(bytes.NewReader(r.raw)).ReadAll()
	must(t, err)
	if len(rows) != len(trail.Events)+1 || !strings.Contains(r.header.Get("Content-Disposition"), "attachment") {
		t.Fatal("incomplete CSV")
	}
	counts := map[string]int{}
	var last int64
	for i, e := range trail.Events {
		counts[e.Type]++
		if e.CreatedAtMs < last || rows[i+1][1] != e.EventID || rows[i+1][3] != e.Type || !json.Valid([]byte(rows[i+1][7])) {
			t.Fatalf("event %d diverged", i)
		}
		last = e.CreatedAtMs
	}
	if counts["start_jam"] != 2 || counts["score_audit"] != 1 || counts["score_audit_note"] != notes || (counts["finalize_bout"] == 1) != final || !bytes.Contains(r.raw, []byte("private review note")) {
		t.Fatalf("missing trail rows: %v", counts)
	}
}

func assertAuditNoteRejections(t *testing.T, o *owner, path, notes, sk, other string, body map[string]string) {
	t.Helper()
	if o.get(path).status != 401 || o.do(http.MethodGet, path, bearer(sk), nil).status != 403 || o.do(http.MethodPost, notes, bearer(sk), body).status != 403 {
		t.Fatal("public or station access to HNSO audit")
	}
	if o.do(http.MethodPost, path+"/missing/notes", bearer(other), body).status != 404 {
		t.Fatal("cannot annotate an unknown correction")
	}
	for _, invalid := range []string{"  ", strings.Repeat("x", 501)} {
		if o.do(http.MethodPost, notes, bearer(other), map[string]string{"note": invalid}).status != 400 {
			t.Fatal("invalid note accepted")
		}
	}
	unkeyed := bearer(other)
	delete(unkeyed, "Idempotency-Key")
	if r := o.do(http.MethodPost, notes, unkeyed, body); r.status != 400 || !bytes.Contains(r.raw, []byte("IDEMPOTENCY_KEY_REQUIRED")) {
		t.Fatalf("unkeyed note: %d %s", r.status, r.raw)
	}
}

func assertAuditPrivacy(t *testing.T, b *backend, o *owner, bout service.BoutView, sk string, cursor int64) {
	t.Helper()
	events := o.do(http.MethodGet, "/api/bouts/"+bout.ID+"/events?after_ts=0", bearer(sk), nil)
	var page service.EventPage
	o.into(events, &page)
	if page.LastEventTs != cursor || page.State.Score.Home != 3 {
		t.Fatal("notes changed the command cursor or score")
	}
	published, err := json.Marshal(b.pub.on(service.PublicChannel(bout.ID)))
	must(t, err)
	for _, raw := range [][]byte{events.raw, published, o.get("/api/bouts/" + bout.ShortCode + "/public-snapshot").raw} {
		for _, private := range []string{"private review note", "score_audit", "entered_at_ms", "before_total", "actor_user_id"} {
			if bytes.Contains(raw, []byte(private)) {
				t.Fatalf("private audit data leaked: %s", private)
			}
		}
	}
}
