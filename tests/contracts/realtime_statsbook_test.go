package contracts

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jamline/internal/service"
)

// Story: AppSync Events asks cmd/appsync-auth about every connect and subscribe. A station token may join its own
// bout's /public and /nso channels, only the Head NSO token may join /hnso, other bouts and publishes are refused, and
// the decision is never cached (ttlOverride 0).
func TestRealtimeAuthorizerBindsChannelsToTheTokensBout(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout, other := o.newBout(t), o.newBout(t)
	sk1 := o.claim(t, bout, "sk1", "phone", "Ben")
	hnso := o.hnsoToken(t, bout)
	cases := []struct {
		name, token, op, channel string
		allow                    bool
	}{
		{"connect with a station token", sk1, "EVENT_CONNECT", "", true},
		{"connect with garbage", "nope", "EVENT_CONNECT", "", false},
		{"station subscribes to its public channel", "Bearer " + sk1, "EVENT_SUBSCRIBE", "/public/" + bout.ID, true},
		{"station subscribes to its nso channel", sk1, "EVENT_SUBSCRIBE", "/nso/" + bout.ID, true},
		{"station cannot read the hnso channel", sk1, "EVENT_SUBSCRIBE", "/hnso/" + bout.ID, false},
		{"hnso reads its hnso channel", hnso, "EVENT_SUBSCRIBE", "/hnso/" + bout.ID, true},
		{"no cross-bout subscribe", sk1, "EVENT_SUBSCRIBE", "/nso/" + other.ID, false},
		{"no wildcard subscribe", hnso, "EVENT_SUBSCRIBE", "/nso/*", false},
		{"clients never publish", hnso, "EVENT_PUBLISH", "/nso/" + bout.ID, false},
	}
	for _, tc := range cases {
		d := b.svc.AuthorizeRealtime(service.RealtimeRequest{Token: tc.token, Operation: tc.op, Channel: tc.channel})
		if d.Authorized != tc.allow || d.TTLOverride != 0 {
			t.Fatalf("%s: got %+v", tc.name, d)
		}
		if d.Authorized && d.HandlerContext["bout_id"] != bout.ID {
			t.Fatalf("%s: handler context must carry the bout, got %v", tc.name, d.HandlerContext)
		}
	}
	clock.advance(13 * time.Hour)
	if d := b.svc.AuthorizeRealtime(service.RealtimeRequest{Token: sk1, Operation: "EVENT_CONNECT"}); d.Authorized {
		t.Fatal("expired tokens must not connect")
	}
}

type fakeQueue struct{ jobs []service.StatsbookJob }

func (f *fakeQueue) EnqueueStatsbook(_ context.Context, job service.StatsbookJob) error {
	f.jobs = append(f.jobs, job)
	return nil
}

// Story: after the final whistle the Head NSO finalizes; the StatsBook export is queued automatically, the worker marks
// it ready, and the owner gets a short-lived private download link. Exports before finalize and for other owners are refused.
func TestStatsbookExportIsQueuedOnFinalizeAndServedPrivately(t *testing.T) {
	clock := newTestClock()
	q, objs := &fakeQueue{}, &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Statsbooks, c.Objects = clock.Now, q, objs
		c.StatsbookTemplateFallback = true
	})
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000}}), &bout)
	sbo := o.claim(t, bout, "sbo", "laptop", "Alex")
	if r := o.post("/api/bouts/"+bout.ID+"/statsbook", map[string]string{}); r.status != http.StatusConflict {
		t.Fatalf("export before finalize must conflict, got %d %s", r.status, r.raw)
	}
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusOK {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}
	if len(q.jobs) != 1 || q.jobs[0].BoutID != bout.ID || q.jobs[0].RequestID == "" {
		t.Fatalf("finalize must enqueue the export, got %v", q.jobs)
	}
	var st service.StatsbookStatus
	o.into(o.get("/api/bouts/"+bout.ID+"/statsbook"), &st)
	if st.Status != "queued" || st.URL != "" {
		t.Fatalf("queued export: %+v", st)
	}
	data, err := b.svc.StatsbookData(context.Background(), bout.ID)
	must(t, err)
	if len(data.Officials) != 1 || data.Officials[0].Name != "Alex" || data.Teams.Home.Name != "Home Rollers" {
		t.Fatalf("exporter input: officials %+v teams %+v", data.Officials, data.Teams)
	}
	must(t, b.svc.FinishStatsbook(context.Background(), q.jobs[0], "ready", "statsbooks/"+bout.ID+".xlsx"))
	o.into(o.get("/api/bouts/"+bout.ID+"/statsbook"), &st)
	if st.Status != "ready" || st.URL != "https://private.example/statsbooks/"+bout.ID+".xlsx?sig" {
		t.Fatalf("ready export: %+v", st)
	}
	stranger := b.newOwner(t)
	if r := stranger.get("/api/bouts/" + bout.ID + "/statsbook"); r.status != http.StatusNotFound {
		t.Fatalf("another owner must get 404, got %d", r.status)
	}
}

// Story: coaches follow the public feed only; the /nso channel carries station locks and official names, so the
// authorizer refuses coach tokens there while stations and the Head NSO still join it.
func TestRealtimeAuthorizerKeepsCoachesOffTheNSOChannel(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	coach1, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-one", "Morgan")
	coach2, _ := claimCoach(t, b, o, bout, service.RoleCoach2, "coach-two", "Riley")
	sk1 := o.claim(t, bout, "sk1", "phone", "Ben")
	hnso := o.hnsoToken(t, bout)
	for _, tc := range []struct {
		name, token, channel string
		allow                bool
	}{
		{"coach1 on nso", coach1, "/nso/" + bout.ID, false},
		{"coach2 on nso", coach2, "/nso/" + bout.ID, false},
		{"coach1 on public", coach1, "/public/" + bout.ID, true},
		{"coach2 on public", coach2, "/public/" + bout.ID, true},
		{"coach1 on hnso", coach1, "/hnso/" + bout.ID, false},
		{"station on nso", sk1, "/nso/" + bout.ID, true},
		{"hnso on nso", hnso, "/nso/" + bout.ID, true},
	} {
		d := b.svc.AuthorizeRealtime(service.RealtimeRequest{Token: tc.token, Operation: "EVENT_SUBSCRIBE", Channel: tc.channel})
		if d.Authorized != tc.allow {
			t.Fatalf("%s: want allow=%v, got %+v", tc.name, tc.allow, d)
		}
	}
	if d := b.svc.AuthorizeRealtime(service.RealtimeRequest{Token: coach1, Operation: "EVENT_CONNECT"}); !d.Authorized {
		t.Fatal("coaches still connect; only the nso subscription is refused")
	}
}
