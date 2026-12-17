package contracts

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"jamline/internal/service"
)

// Story: Ben scans the bout QR on his phone and asks to be Penalty Lineup Tracker 1. His phone polls with its claim secret
// and sees 202 while the Head NSO reviews, 200 with a scoped token once approved, and nobody holding only the request id
// can collect that token.
func TestNamedRoleClaimFlowsThroughHeadNSOApproval(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	phone := b.browser(t)
	var created service.RoleRequestCreated
	r := phone.post("/api/bouts/"+bout.ID+"/role-requests", service.RoleRequest{Role: "plt1", DeviceID: "ben-phone", OfficialName: "Ben", JoinPIN: bout.JoinPIN})
	if r.status != http.StatusCreated {
		t.Fatalf("role request: %d %s", r.status, r.raw)
	}
	phone.into(r, &created)
	if len(b.pub.on(service.HNSOChannel(bout.ID))) != 1 {
		t.Fatal("the Head NSO console must hear the request on /hnso/{bout_id}")
	}
	poll := func(secret string) response {
		return phone.do(http.MethodGet, "/api/bouts/"+bout.ID+"/role-requests/"+created.RequestID, map[string]string{"X-Claim-Secret": secret}, nil)
	}
	if p := poll(created.ClaimSecret); p.status != http.StatusAccepted || p.body["status"] != "pending" {
		t.Fatalf("pending poll: %d %s", p.status, p.raw)
	}
	if p := poll("wrong-secret"); p.status != http.StatusNotFound {
		t.Fatalf("a wrong claim secret must look like a missing request, got %d", p.status)
	}
	var locks service.RoleLocksView
	o.into(o.get("/api/bouts/"+bout.ID+"/role-locks"), &locks)
	if len(locks.Requests) != 1 || locks.Requests[0].OfficialName != "Ben" || locks.JoinPIN != bout.JoinPIN || len(locks.Stations) != len(service.LeaseRoles) {
		t.Fatalf("role-locks view: %+v", locks)
	}
	if a := o.post("/api/bouts/"+bout.ID+"/role-locks/approve", map[string]string{"request_id": created.RequestID}); a.status != http.StatusOK || a.body["lease_epoch"].(float64) != 2 {
		t.Fatalf("approve: %d %s", a.status, a.raw)
	}
	p := poll(created.ClaimSecret)
	if p.status != http.StatusOK || p.body["token"] == nil || p.body["role"] != "plt1" {
		t.Fatalf("approved poll: %d %s", p.status, p.raw)
	}
	var snap service.NSOSnapshot
	phone.into(phone.do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", map[string]string{"Authorization": "Bearer " + p.body["token"].(string)}, nil), &snap)
	if snap.Role != "plt1" || snap.OfficialName != "Ben" || len(snap.Sponsors) != 0 {
		t.Fatalf("nso snapshot: role=%s name=%s sponsors=%d", snap.Role, snap.OfficialName, len(snap.Sponsors))
	}
}

// Story: an unauthenticated caller with the QR floods requests, guesses PINs, or asks for a role that has no station;
// the wrong PIN and unknown roles are refused and the 26th pending request is capped.
func TestRoleRequestsNeedTheJoinPINAndPendingClaimsAreCapped(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := b.browser(t)
	path := "/api/bouts/" + bout.ID + "/role-requests"
	if r := c.post(path, service.RoleRequest{Role: "sbo", DeviceID: "d", OfficialName: "Eve", JoinPIN: "000000x"}); r.status != http.StatusForbidden {
		t.Fatalf("wrong PIN must be 403, got %d", r.status)
	}
	for _, role := range []string{"hnso", "admin"} {
		if r := c.post(path, service.RoleRequest{Role: role, DeviceID: "d", OfficialName: "Eve", JoinPIN: bout.JoinPIN}); r.status != http.StatusBadRequest {
			t.Fatalf("role %s has no claimable station; got %d", role, r.status)
		}
	}
	for i := range 25 {
		if r := c.post(path, service.RoleRequest{Role: "sk1", DeviceID: "flood-" + randomID(), OfficialName: "Flood", JoinPIN: bout.JoinPIN}); r.status != http.StatusCreated {
			t.Fatalf("request %d: %d %s", i, r.status, r.raw)
		}
	}
	if r := c.post(path, service.RoleRequest{Role: "sk2", DeviceID: "one-more", OfficialName: "Late", JoinPIN: bout.JoinPIN}); r.status != http.StatusTooManyRequests {
		t.Fatalf("the 26th pending request must be 429, got %d", r.status)
	}
	newPIN := rotateDistinctJoinPIN(t, o, bout.ID, bout.JoinPIN)
	var locks service.RoleLocksView
	o.into(o.get("/api/bouts/"+bout.ID+"/role-locks"), &locks)
	if err := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"request_id": locks.Requests[0].RequestID}); err.status != http.StatusOK {
		t.Fatalf("decline pending: %d", err.status)
	}
	if r := c.post(path, service.RoleRequest{Role: "sk2", DeviceID: "old-pin", OfficialName: "Late", JoinPIN: bout.JoinPIN}); r.status != http.StatusForbidden {
		t.Fatalf("the rotated-out PIN must stop working, got %d", r.status)
	}
	if r := c.post(path, service.RoleRequest{Role: "sk2", DeviceID: "new-pin", OfficialName: "Late", JoinPIN: newPIN}); r.status != http.StatusCreated {
		t.Fatalf("the new PIN must work once a slot frees, got %d %s", r.status, r.raw)
	}
}

func rotateDistinctJoinPIN(t *testing.T, o *owner, boutID, oldPIN string) string {
	t.Helper()
	var pin map[string]string
	for range 5 {
		o.into(o.post("/api/bouts/"+boutID+"/rotate-pin", map[string]string{}), &pin)
		if pin["join_pin"] != "" && pin["join_pin"] != oldPIN {
			return pin["join_pin"]
		}
	}
	t.Fatalf("rotate-pin failed to produce a distinct non-empty PIN: %+v", pin)
	return ""
}

// Story: the SBO laptop dies mid-bout. The Head NSO approves a spare laptop for SBO (Transfer Master Clock); the old
// laptop's token still verifies but its lease is stale, its claim poll reports 410, and the spare runs the clock.
func TestTransferMasterClockFencesTheOldLaptop(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	old := o.claim(t, bout, "sbo", "laptop-a", "Alex")
	b.command(t, old, bout.ID, service.Command{Type: "start_jam"})
	spare := o.claim(t, bout, "sbo", "laptop-b", "Alex")
	if err := b.commandErr(old, bout.ID, service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("old SBO must be fenced with LEASE_STALE, got %v", err)
	}
	r := b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(old), service.Command{Type: "end_jam"})
	if r.status != http.StatusConflict || r.code() != "LEASE_STALE" {
		t.Fatalf("HTTP fencing: %d %s", r.status, r.raw)
	}
	b.command(t, spare, bout.ID, service.Command{Type: "end_jam"})
	var locks service.RoleLocksView
	o.into(o.get("/api/bouts/"+bout.ID+"/role-locks"), &locks)
	var revokedIDs []string
	for _, rq := range locks.Requests {
		if rq.Role == "sbo" && rq.Status == "revoked" {
			revokedIDs = append(revokedIDs, rq.RequestID)
		}
	}
	if len(revokedIDs) != 1 {
		t.Fatalf("the replaced SBO request must be revoked: %+v", locks.Requests)
	}
	epochBefore := b.count(t, `SELECT lease_epoch FROM bout_role_leases WHERE bout_id = $1 AND role = 'sbo'`, bout.ID)
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"request_id": revokedIDs[0]}); r.status != http.StatusOK {
		t.Fatalf("idempotent revoke of already-revoked request: %d %s", r.status, r.raw)
	}
	if epochAfter := b.count(t, `SELECT lease_epoch FROM bout_role_leases WHERE bout_id = $1 AND role = 'sbo'`, bout.ID); epochAfter != epochBefore {
		t.Fatalf("revoking an already-revoked request must not bump lease_epoch: %d -> %d", epochBefore, epochAfter)
	}
	b.command(t, spare, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, spare, bout.ID, service.Command{Type: "end_jam"})
	if err := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"role": "sbo"}); err.status != http.StatusOK {
		t.Fatalf("free station: %d", err.status)
	}
	if err := b.commandErr(spare, bout.ID, service.Command{Type: "start_jam"}); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("a freed station must fence its device, got %v", err)
	}
}

// Story: revoking a bench coach request and later re-approving the same device_id (or approving a second request from it)
// must never restore access to the revoked token.
func TestCoachReapprovalDoesNotUnrevokeOldToken(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)

	tok1, req1 := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-ipad", "Morgan")
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"request_id": req1}); r.status != http.StatusOK {
		t.Fatalf("revoke req1: %d %s", r.status, r.raw)
	}
	tok2, req2 := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-ipad", "Morgan")
	tok3, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-ipad", "Morgan")

	dev := b.browser(t)
	if r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tok1), nil); r.status != http.StatusConflict || r.code() != "LEASE_STALE" {
		t.Fatalf("revoked coach token must stay rejected after re-approval, got %d %s", r.status, r.raw)
	}
	if r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tok2), nil); r.status != http.StatusOK {
		t.Fatalf("newly approved coach token must work, got %d %s", r.status, r.raw)
	}
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"request_id": req2}); r.status != http.StatusOK {
		t.Fatalf("revoke req2: %d %s", r.status, r.raw)
	}
	if r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tok2), nil); r.status != http.StatusConflict || r.code() != "LEASE_STALE" {
		t.Fatalf("revoked req2 token must be fenced even while req3 is active, got %d %s", r.status, r.raw)
	}
	if r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tok3), nil); r.status != http.StatusOK {
		t.Fatalf("concurrent req3 token must remain active, got %d %s", r.status, r.raw)
	}
}

// Story: repeated wrong join-PIN guesses for a bout are throttled with 429 until the window elapses or the PIN rotates.
func TestJoinPINBruteForceIsRateLimited(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := b.browser(t)
	path := "/api/bouts/" + bout.ID + "/role-requests"
	for i := range 10 {
		if r := c.post(path, service.RoleRequest{Role: "sk1", DeviceID: "guess", OfficialName: "Eve", JoinPIN: "badpin"}); r.status != http.StatusForbidden {
			t.Fatalf("wrong PIN attempt %d must be 403, got %d", i+1, r.status)
		}
	}
	if r := c.post(path, service.RoleRequest{Role: "sk1", DeviceID: "guess", OfficialName: "Eve", JoinPIN: bout.JoinPIN}); r.status != http.StatusTooManyRequests {
		t.Fatalf("11th attempt inside throttle window must be 429, got %d %s", r.status, r.raw)
	}
	clock.advance(2 * time.Minute)
	if r := c.post(path, service.RoleRequest{Role: "sk1", DeviceID: "valid", OfficialName: "Eve", JoinPIN: bout.JoinPIN}); r.status != http.StatusCreated {
		t.Fatalf("valid PIN after throttle window must succeed, got %d %s", r.status, r.raw)
	}
}

func TestHNSOConfirmsEarlyFinalization(t *testing.T) {
	b := auditBackend(t, newTestClock())
	o := b.newOwner(t)
	bout := o.newBout(t)
	token := o.hnsoToken(t, bout)
	b.command(t, token, bout.ID, service.Command{Type: "start_jam"})
	path := "/api/bouts/" + bout.ID + "/finalize"
	if r := o.post(path, map[string]bool{"force": false}); r.status != http.StatusConflict {
		t.Fatalf("unguarded final: %s", r.raw)
	}
	if r := o.post(path, map[string]bool{"force": true}); r.status != http.StatusOK {
		t.Fatalf("early final: %s", r.raw)
	}
	s, err := b.svc.NSOSnapshot(t.Context(), token, bout.ID)
	must(t, err)
	if s.State.JamClock.Running || s.State.PeriodClock.Running {
		t.Fatal("final clocks running")
	}
}

// Story: the Head NSO signs the bout off. Finalize refuses while play is unfinished, then sets final and bumps every
// station's lease_epoch, so NSO tokens stop committing, claim polls report 410, and new requests are closed.
func TestFinalizeBumpsEveryLeaseAndClosesTheBout(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000}}), &bout)
	c := o.fullCrew(t, bout)
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusConflict {
		t.Fatalf("finalize before regulation ends must conflict, got %d", r.status)
	}
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	epochs := b.count(t, `SELECT COALESCE(SUM(lease_epoch), 0) FROM bout_role_leases WHERE bout_id = $1`, bout.ID)
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusOK {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}
	if after := b.count(t, `SELECT COALESCE(SUM(lease_epoch), 0) FROM bout_role_leases WHERE bout_id = $1`, bout.ID); after != epochs+len(service.LeaseRoles) {
		t.Fatalf("finalize must bump all %d lease epochs: %d -> %d", len(service.LeaseRoles), epochs, after)
	}
	for tok, cmd := range map[string]service.Command{
		c.sbo: {Type: "start_jam"},
		c.sk1: {Type: "set_lead", Period: 1, Jam: 1, Value: yes},
		c.pt:  {Type: "record_penalty", Team: "home", Period: 1, Jam: 1, SkaterID: o.skater(o.home, "12"), Code: "B"},
	} {
		if err := b.commandErr(tok, bout.ID, cmd); !errors.Is(err, service.ErrBoutFinal) {
			t.Fatalf("commands after finalize must be BOUT_FINAL, got %v", err)
		}
	}
	if r := b.browser(t).post("/api/bouts/"+bout.ID+"/role-requests", service.RoleRequest{Role: "sk1", DeviceID: "x", OfficialName: "X", JoinPIN: bout.JoinPIN}); r.status != http.StatusGone {
		t.Fatalf("role requests after finalize must be 410, got %d", r.status)
	}
	var hnsoGrant service.TokenGrant
	o.into(o.post("/api/bouts/"+bout.ID+"/hnso-token", map[string]string{}), &hnsoGrant)
	if r := b.browser(t).do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", map[string]string{"Authorization": "Bearer " + hnsoGrant.Token}, nil); r.status != http.StatusOK {
		t.Fatalf("hnso must be able to revisit finalized bout snapshot for stats, got %d %s", r.status, r.raw)
	}
	if err := b.commandErr(hnsoGrant.Token, bout.ID, service.Command{Type: "start_jam"}); !errors.Is(err, service.ErrBoutFinal) {
		t.Fatalf("hnso commands after finalize must still be BOUT_FINAL, got %v", err)
	}
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusGone {
		t.Fatalf("second finalize must be 410, got %d", r.status)
	}
}
