package contracts

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jamline/internal/service"
)

func claimCoach(t *testing.T, b *backend, o *owner, bout service.BoutView, role, deviceID, name string) (token string, requestID string) {
	t.Helper()
	dev := b.browser(t)
	r := dev.post("/api/bouts/"+bout.ID+"/role-requests", service.RoleRequest{
		Role: role, DeviceID: deviceID, OfficialName: name, JoinPIN: bout.JoinPIN,
	})
	if r.status != http.StatusCreated {
		t.Fatalf("coach request %s: %d %s", name, r.status, r.raw)
	}
	var created service.RoleRequestCreated
	dev.into(r, &created)
	if a := o.post("/api/bouts/"+bout.ID+"/role-locks/approve", map[string]string{"request_id": created.RequestID}); a.status != http.StatusOK {
		t.Fatalf("approve coach %s: %d %s", name, a.status, a.raw)
	}
	p := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/role-requests/"+created.RequestID, map[string]string{"X-Claim-Secret": created.ClaimSecret}, nil)
	if p.status != http.StatusOK || p.body["token"] == nil {
		t.Fatalf("poll approved coach %s: %d %s", name, p.status, p.raw)
	}
	return p.body["token"].(string), created.RequestID
}

// Story: two Home bench coaches (Bench Coach and Lineup Manager) both join with the bout PIN and are approved by the
// Head NSO. Both devices stay active simultaneously without touching NSO station leases; revoking one device fences
// only that device with 409 LEASE_STALE while the second coach remains connected.
func TestCoachMultiDeviceApprovalAndPerDeviceRevocation(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)

	tokA, reqA := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-ipad", "Morgan")
	tokB, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-phone", "Casey")

	// Station leases remain untouched (still only the NSO LeaseRoles, all unlocked at epoch 1).
	if n := b.count(t, `SELECT COUNT(*) FROM bout_role_leases WHERE bout_id = $1 AND active_device_id IS NULL AND lease_epoch = 1`, bout.ID); n != len(service.LeaseRoles) {
		t.Fatalf("coach approvals must not touch bout_role_leases: got %d untouched of %d", n, len(service.LeaseRoles))
	}

	devA := b.browser(t)
	devB := b.browser(t)
	if r := devA.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tokA), nil); r.status != http.StatusOK {
		t.Fatalf("coach A snapshot: %d %s", r.status, r.raw)
	}
	if r := devB.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tokB), nil); r.status != http.StatusOK {
		t.Fatalf("coach B snapshot: %d %s", r.status, r.raw)
	}

	// Revoking coach A by request_id fences only coach A; coach B stays live.
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"request_id": reqA}); r.status != http.StatusOK {
		t.Fatalf("revoke coach A: %d %s", r.status, r.raw)
	}
	if r := devA.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tokA), nil); r.status != http.StatusConflict || r.code() != "LEASE_STALE" {
		t.Fatalf("revoked coach A must get 409 LEASE_STALE, got %d %s", r.status, r.raw)
	}
	if r := devB.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(tokB), nil); r.status != http.StatusOK {
		t.Fatalf("coach B must remain active after revoking coach A, got %d %s", r.status, r.raw)
	}
}

// Story: a Home bench coach reads coach-snapshot during a live jam with both teams' rosters, lineups, penalties, and
// active box trips present. The snapshot exposes only Home's roster, lineups, penalties, and box trips—never Away's
// private data, NSO stations, or join PIN—and coach tokens are rejected from NSO commands and nso-snapshot.
func TestCoachSnapshotOwnTeamIsolationAndReadOnlyEnforcement(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)

	sbo := o.claim(t, bout, "sbo", "sbo-1", "Alex")
	plt := o.claim(t, bout, "plt", "plt-1", "Taylor")
	pt := o.claim(t, bout, "pt", "pt-1", "Pat")
	pbt := o.claim(t, bout, "pbt", "pbt-1", "Bo")
	coachHome, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "home-coach", "Morgan")
	coachAway, _ := claimCoach(t, b, o, bout, service.RoleCoach2, "away-coach", "Riley")

	h1, h2, h3, h4, h5 := o.skater(o.home, "12"), o.skater(o.home, "7"), o.skater(o.home, "21"), o.skater(o.home, "33"), o.skater(o.home, "44")
	a1, a2, a3, a4, a5 := o.skater(o.away, "9"), o.skater(o.away, "3"), o.skater(o.away, "17"), o.skater(o.away, "55"), o.skater(o.away, "66")

	// Start Jam 1, set lineups, penalties, and box trips for BOTH Home and Away.
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, plt, bout.ID, service.Command{
		Type: "set_jam_lineup", Team: "home", Period: 1, Jam: 1,
		Lineup: &service.Lineup{Jammer: h1, Pivot: h2, Blockers: []string{h3, h4, h5}},
	})
	b.command(t, plt, bout.ID, service.Command{
		Type: "set_jam_lineup", Team: "away", Period: 1, Jam: 1,
		Lineup: &service.Lineup{Jammer: a1, Pivot: a2, Blockers: []string{a3, a4, a5}},
	})
	b.command(t, pt, bout.ID, service.Command{Type: "record_penalty", Team: "home", Period: 1, Jam: 1, SkaterID: h3, Code: "B"})
	b.command(t, pt, bout.ID, service.Command{Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: a3, Code: "X"})
	b.command(t, pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "home", SkaterID: h3, Penalties: 1})
	b.command(t, pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "away", SkaterID: a3, Penalties: 1})

	// Away coach saves a private Next Jam plan; Home coach must never see it.
	awayClient := b.browser(t)
	if r := awayClient.do(http.MethodPut, "/api/bouts/"+bout.ID+"/coach-plan", bearer(coachAway), service.CoachPlanInput{
		JammerID: a1, PivotID: a2, BlockerIDs: []string{a3, a4, a5},
	}); r.status != http.StatusOK {
		t.Fatalf("save away coach plan: %d %s", r.status, r.raw)
	}

	homeClient := b.browser(t)
	r := homeClient.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(coachHome), nil)
	if r.status != http.StatusOK {
		t.Fatalf("home coach snapshot: %d %s", r.status, r.raw)
	}
	raw := string(r.raw)
	for _, forbidden := range []string{a1, a2, a3, `"join_pin"`, `"stations"`, bout.JoinPIN} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("home coach snapshot leaked %s: %s", forbidden, raw)
		}
	}
	var snap service.CoachSnapshot
	homeClient.into(r, &snap)
	if snap.Side != "home" || len(snap.Roster) == 0 || len(snap.Lineups) != 1 || len(snap.Penalties) != 1 || len(snap.Box) != 1 {
		t.Fatalf("home coach snapshot missing own data: side=%s roster=%d lineups=%d pen=%d box=%d",
			snap.Side, len(snap.Roster), len(snap.Lineups), len(snap.Penalties), len(snap.Box))
	}
	if snap.NextJamPlan != nil {
		t.Fatalf("home coach must not see away coach plan: %+v", snap.NextJamPlan)
	}
	if len(snap.State.Teams.Away.Box) != 0 || len(snap.State.Teams.Away.PenaltyCounts) != 0 || len(snap.State.Teams.Away.Ineligible) != 0 {
		t.Fatalf("opponent state must be scrubbed in coach snapshot: %+v", snap.State.Teams.Away)
	}

	// Coach tokens must be rejected by ApplyCommand and nso-snapshot with 403 ROLE_NOT_PERMITTED.
	if r := homeClient.do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(coachHome), service.Command{Type: "end_jam"}); r.status != http.StatusForbidden || r.code() != "ROLE_NOT_PERMITTED" {
		t.Fatalf("coach ApplyCommand must be 403 ROLE_NOT_PERMITTED, got %d %s", r.status, r.raw)
	}
	if r := homeClient.do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", bearer(coachHome), nil); r.status != http.StatusForbidden || r.code() != "ROLE_NOT_PERMITTED" {
		t.Fatalf("coach nso-snapshot must be 403 ROLE_NOT_PERMITTED, got %d %s", r.status, r.raw)
	}
}

// Story: Bench Coach A saves a Next Jam plan for Jam 2; Bench Coach B on the same team reads it via coach-snapshot;
// invalid plans (duplicate skater, >3 blockers, opponent skater) are rejected; saving never publishes to /public/;
// and once SBO starts Jam 2, the old plan automatically expires and returns null.
func TestCoachPlanSyncValidationAndAutoClearOnJamStart(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)

	sbo := o.claim(t, bout, "sbo", "sbo-1", "Alex")
	coachA, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-a", "Morgan")
	coachB, _ := claimCoach(t, b, o, bout, service.RoleCoach1, "coach-b", "Casey")
	clientA := b.browser(t)
	clientB := b.browser(t)

	h1, h2, h3, h4, h5 := o.skater(o.home, "12"), o.skater(o.home, "7"), o.skater(o.home, "21"), o.skater(o.home, "33"), o.skater(o.home, "44")
	a1 := o.skater(o.away, "9")

	// Start Jam 1 so upcoming jam is P1 J2.
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	pubBefore := len(b.pub.on(service.PublicChannel(bout.ID)))

	// Validation: opponent skater, duplicate skater, >3 blockers must all be rejected with 400.
	badPlans := []service.CoachPlanInput{
		{JammerID: a1, PivotID: h2, BlockerIDs: []string{h3}},
		{JammerID: h1, PivotID: h1, BlockerIDs: []string{h3}},
		{JammerID: h1, PivotID: h2, BlockerIDs: []string{h3, h4, h5, h1}},
	}
	for i, bad := range badPlans {
		if r := clientA.do(http.MethodPut, "/api/bouts/"+bout.ID+"/coach-plan", bearer(coachA), bad); r.status != http.StatusBadRequest {
			t.Fatalf("bad plan %d must be 400, got %d %s", i, r.status, r.raw)
		}
	}

	// Valid plan saved by Coach A for P1 J2.
	r := clientA.do(http.MethodPut, "/api/bouts/"+bout.ID+"/coach-plan", bearer(coachA), service.CoachPlanInput{
		JammerID: h1, PivotID: h2, BlockerIDs: []string{h3, h4, h5},
	})
	if r.status != http.StatusOK {
		t.Fatalf("save coach plan: %d %s", r.status, r.raw)
	}
	var saved service.CoachPlanView
	clientA.into(r, &saved)
	if saved.TargetPeriod != 1 || saved.TargetJam != 2 || saved.JammerID != h1 || saved.PivotID != h2 || len(saved.BlockerIDs) != 3 {
		t.Fatalf("unexpected saved plan: %+v", saved)
	}
	if len(b.pub.on(service.PublicChannel(bout.ID))) != pubBefore {
		t.Fatal("saving a coach plan must not publish to /public/")
	}

	// Coach B sees the synced plan for P1 J2.
	var snapB service.CoachSnapshot
	clientB.into(clientB.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(coachB), nil), &snapB)
	if snapB.NextPeriod != 1 || snapB.NextJam != 2 || snapB.NextJamPlan == nil || snapB.NextJamPlan.JammerID != h1 {
		t.Fatalf("coach B must see synced plan for P1 J2, got %+v", snapB.NextJamPlan)
	}

	// End Jam 1 -> plan still targets upcoming P1 J2.
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	var snapLineup service.CoachSnapshot
	clientB.into(clientB.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(coachB), nil), &snapLineup)
	if snapLineup.NextJamPlan == nil || snapLineup.NextJamPlan.TargetJam != 2 {
		t.Fatalf("plan must remain visible during lineup before Jam 2 starts, got %+v", snapLineup.NextJamPlan)
	}

	// Start Jam 2 -> upcoming jam advances to P1 J3, old plan expires automatically (null).
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	r2 := clientB.do(http.MethodGet, "/api/bouts/"+bout.ID+"/coach-snapshot", bearer(coachB), nil)
	var rawMap map[string]any
	if err := json.Unmarshal(r2.raw, &rawMap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if rawMap["next_jam_plan"] != nil {
		t.Fatalf("old plan must auto-clear to null once Jam 2 starts, got %v", rawMap["next_jam_plan"])
	}
	var snapAfter service.CoachSnapshot
	clientB.into(r2, &snapAfter)
	if snapAfter.NextPeriod != 1 || snapAfter.NextJam != 3 {
		t.Fatalf("expected upcoming jam P1 J3, got P%d J%d", snapAfter.NextPeriod, snapAfter.NextJam)
	}
}
