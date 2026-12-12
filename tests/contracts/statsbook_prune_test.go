package contracts

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jamline/internal/service"
	"jamline/internal/statsbook"
)

// Story: finishing a StatsBook export also sweeps command idempotency keys older than a day, since no other job does,
// while keys still inside their replay window survive.
func TestStatsbookWorkerPrunesExpiredIdempotencyKeys(t *testing.T) {
	clock := newTestClock()
	q := &fakeQueue{}
	objects := &memObjects{puts: make(map[string][]byte), bucket: "books"}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Statsbooks, c.Objects = clock.Now, q, objects
		c.StatsbookTemplateFallback = true
	})
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000}}), &bout)
	sbo := o.claim(t, bout, "sbo", "desk", "Alex")
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusOK || len(q.jobs) != 1 {
		t.Fatalf("finalize: %d %s jobs %v", r.status, r.raw, q.jobs)
	}
	// The contract database is shared across runs, so clear any older backlog first; the worker sweeps only a bounded amount.
	for {
		n, err := b.svc.PruneIdempotencyKeys(context.Background(), 5000)
		must(t, err)
		if n < 5000 {
			break
		}
	}
	_, err := b.pool.Exec(context.Background(), `INSERT INTO idempotency_keys (bout_id, idempotency_key, request_hash, response_json, created_at)
		VALUES ($1, 'stale-1', 'h', '{}', $2), ($1, 'stale-2', 'h', '{}', $2), ($1, 'fresh-1', 'h', '{}', $3)`,
		bout.ID, clock.Now().Add(-25*time.Hour), clock.Now().Add(-23*time.Hour))
	must(t, err)
	fresh := b.count(t, `SELECT COUNT(*) FROM idempotency_keys WHERE bout_id = $1 AND idempotency_key NOT LIKE 'stale-%'`, bout.ID)

	worker := statsbook.Worker{Service: b.svc, Objects: objects, Bucket: "books", Template: statsbookTemplateWithMarker(t, "prune")}
	must(t, worker.Export(context.Background(), q.jobs[0]))

	if n := b.count(t, `SELECT COUNT(*) FROM idempotency_keys WHERE bout_id = $1 AND idempotency_key LIKE 'stale-%'`, bout.ID); n != 0 {
		t.Fatalf("keys older than 24h must be pruned, %d remain", n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM idempotency_keys WHERE bout_id = $1 AND idempotency_key NOT LIKE 'stale-%'`, bout.ID); n != fresh || n < 3 {
		t.Fatalf("keys inside the replay window must survive: had %d, now %d", fresh, n)
	}
}
