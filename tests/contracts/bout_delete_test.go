package contracts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"jamline/internal/service"
	"jamline/internal/store"
)

// fillBoutLog bulk-inserts event and idempotency rows so a delete has to drain more than one 500-row batch of each.
func fillBoutLog(t *testing.T, b *backend, boutID string, events, keys int) {
	t.Helper()
	ctx := context.Background()
	_, err := b.pool.Exec(ctx, `INSERT INTO bout_events (bout_id, created_at_ms, event_id, actor_name, actor_role, event_type, payload_json)
		SELECT $1, g, 'ev_' || g, 'Filler', 'sbo', 'filler', '{}' FROM generate_series(1, $2::int) AS g`, boutID, events)
	must(t, err)
	_, err = b.pool.Exec(ctx, `INSERT INTO idempotency_keys (bout_id, idempotency_key, request_hash, response_json, created_at)
		SELECT $1, 'key_' || g, 'hash', '{}', NOW() FROM generate_series(1, $2::int) AS g`, boutID, keys)
	must(t, err)
}

func assertBoutPurged(t *testing.T, b *backend, boutID string) {
	t.Helper()
	for _, table := range []string{"bouts", "bout_events", "idempotency_keys", "bout_role_leases", "bout_role_locks", "bout_teams", "bout_clock_snapshots"} {
		if n := b.count(t, `SELECT COUNT(*) FROM `+table+` WHERE bout_id = $1`, boutID); n != 0 {
			t.Fatalf("%s still holds %d rows for deleted bout", table, n)
		}
	}
}

// markDeleting leaves the bout as an interrupted delete would: fenced, with its rows not yet drained.
func markDeleting(t *testing.T, b *backend, boutID string) {
	t.Helper()
	_, err := b.pool.Exec(context.Background(), `UPDATE bouts SET status = 'deleting' WHERE bout_id = $1`, boutID)
	must(t, err)
}

// Story: deleting a long bout drains its event log and idempotency keys in batches, so a bout with more rows than one
// DSQL transaction may touch still deletes cleanly.
func TestDeletingBoutDrainsLargeEventLogInBatches(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	o.claim(t, bout, "sbo", "dev-sbo", "Scoreboard")
	fillBoutLog(t, b, bout.ID, 1203, 1100)

	if r := o.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("delete large bout: %d %s", r.status, r.raw)
	}
	assertBoutPurged(t, b, bout.ID)
}

// Story: while a bout is being deleted, every station, coach, spectator, and HNSO call answers as though it is already
// gone, and running the delete again finishes the job.
func TestBoutBeingDeletedIsGoneForEveryCallerAndDeleteResumes(t *testing.T) {
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Statsbooks, c.Objects = &fakeQueue{}, &fakeObjects{}
		c.StatsbookTemplateFallback = true
	})
	o := b.newOwner(t)
	bout := o.newBout(t)
	kept := o.newBout(t)
	sbo := o.claim(t, bout, "sbo", "dev-sbo", "Scoreboard")
	coach, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "dev-coach", "Coach")
	hnso := o.hnsoToken(t, bout)
	fillBoutLog(t, b, bout.ID, 520, 510)
	markDeleting(t, b, bout.ID)

	ctx := context.Background()
	for name, err := range map[string]error{
		"station command": b.commandErr(sbo, bout.ID, service.Command{Type: "start_jam"}),
		"hnso command":    b.commandErr(hnso, bout.ID, service.Command{Type: "start_jam"}),
		"nso snapshot":    second(b.svc.NSOSnapshot(ctx, hnso, bout.ID)),
		"coach snapshot":  second(b.svc.CoachSnapshot(ctx, coach, bout.ID)),
		"statsbook data":  second(b.svc.StatsbookData(ctx, bout.ID)),
	} {
		if !errors.Is(err, service.ErrBoutNotFound) {
			t.Fatalf("%s on a deleting bout must be ErrBoutNotFound, got %v", name, err)
		}
	}

	dev := b.browser(t)
	if r := dev.post("/api/bouts/"+bout.ID+"/role-requests", service.RoleRequest{Role: "jt", DeviceID: "dev-jt", OfficialName: "JT", JoinPIN: bout.JoinPIN}); r.status != http.StatusNotFound {
		t.Fatalf("role request on a deleting bout must 404, got %d %s", r.status, r.raw)
	}
	if r := dev.get("/api/bouts/" + bout.ShortCode + "/public-snapshot"); r.status != http.StatusNotFound {
		t.Fatalf("public snapshot of a deleting bout must 404, got %d %s", r.status, r.raw)
	}
	owner := []struct{ method, path string }{
		{http.MethodGet, "/api/bouts/" + bout.ID},
		{http.MethodPut, "/api/bouts/" + bout.ID},
		{http.MethodPost, "/api/bouts/" + bout.ID + "/finalize"},
		{http.MethodPost, "/api/bouts/" + bout.ID + "/hnso-token"},
		{http.MethodPost, "/api/bouts/" + bout.ID + "/rotate-pin"},
		{http.MethodPost, "/api/bouts/" + bout.ID + "/statsbook"},
		{http.MethodGet, "/api/bouts/" + bout.ID + "/statsbook"},
		{http.MethodGet, "/api/bouts/" + bout.ID + "/role-locks"},
	}
	for _, c := range owner {
		body := map[string]any{}
		if c.method == http.MethodPut {
			body["title"] = "Renamed"
		}
		if r := o.do(c.method, c.path, nil, body); r.status != http.StatusNotFound {
			t.Fatalf("%s %s on a deleting bout must 404, got %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	var list struct {
		Bouts []service.BoutView `json:"bouts"`
	}
	o.into(o.get("/api/bouts"), &list)
	if len(list.Bouts) != 1 || list.Bouts[0].ID != kept.ID {
		t.Fatalf("bout list must hide the deleting bout and keep the other, got %+v", list.Bouts)
	}

	if r := o.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("retrying delete of a deleting bout: %d %s", r.status, r.raw)
	}
	assertBoutPurged(t, b, bout.ID)
}

// Story: deleting an account removes every owned bout through the same batched path, including large bouts and one a
// previous attempt left half-deleted.
func TestDeleteAccountPurgesLargeAndHalfDeletedBouts(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	big := o.newBout(t)
	stuck := o.newBout(t)
	fillBoutLog(t, b, big.ID, 1001, 750)
	fillBoutLog(t, b, stuck.ID, 600, 20)
	markDeleting(t, b, stuck.ID)

	if r := o.do(http.MethodDelete, "/api/auth/me", nil, map[string]string{"confirm_email": o.email}); r.status != http.StatusOK {
		t.Fatalf("delete account: %d %s", r.status, r.raw)
	}
	assertBoutPurged(t, b, big.ID)
	assertBoutPurged(t, b, stuck.ID)
}

// Story: deleting an account with many owned teams and skaters deletes teams in bounded chunks without hitting per-tx row caps.
func TestDeleteAccountPurgesMultipleOwnedTeamsInChunks(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	ctx := context.Background()
	userID := o.session(t).UserID

	skaters := make([]service.SkaterInput, 6)
	for j := range skaters {
		skaters[j] = service.SkaterInput{
			Number: fmt.Sprintf("%d", 10+j),
			Name:   fmt.Sprintf("Skater %d", j),
		}
	}
	for i := range 12 {
		r := o.post("/api/teams", service.TeamInput{
			Name:     fmt.Sprintf("Chunk Team %d", i),
			ColorHex: "#e94b5a",
			Skaters:  skaters,
		})
		if r.status != http.StatusCreated {
			t.Fatalf("create team %d: %d %s", i, r.status, r.raw)
		}
	}

	if r := o.do(http.MethodDelete, "/api/auth/me", nil, map[string]string{"confirm_email": o.email}); r.status != http.StatusOK {
		t.Fatalf("delete account: %d %s", r.status, r.raw)
	}
	var remaining []store.Team
	must(t, b.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		remaining, err = tx.TeamsByOwner(ctx, userID)
		return err
	}))
	if len(remaining) != 0 {
		t.Fatalf("expected all owned teams deleted, found %d remaining", len(remaining))
	}
}

func second[T any](_ T, err error) error { return err }
