package contracts

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jamline/internal/service"
)

// Story: Ben scans the bout QR, claims SK1 by name, the Head NSO approves in one tap, and Ben's phone gets a scoped token that writes as "Ben".
func TestVolunteerClaimsNamedRoleThroughHNSOApproval(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)

	resp, body := b.post(t, "/api/bouts/"+bout+"/role-requests", nil,
		map[string]string{"role": "sk1", "device_id": "phone-ben", "official_name": "Ben", "join_pin": joinPIN})
	if resp.StatusCode != http.StatusAccepted || body["status"] != "pending" {
		t.Fatalf("role request should queue as pending, got %d %v", resp.StatusCode, body)
	}
	alerts := b.pub.on("/bouts/" + bout + "/hnso")
	if len(alerts) != 1 || alerts[0].(service.RoleRequestedDelta).OfficialName != "Ben" {
		t.Fatalf("the Head NSO should be alerted once with Ben's claim, got %+v", alerts)
	}

	approve := map[string]string{"role": "sk1", "device_id": "phone-ben"}
	if resp, _ := b.post(t, "/api/bouts/"+bout+"/role-locks/approve", nil, approve); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("approval without the HNSO login must be refused, got %d", resp.StatusCode)
	}
	resp, body = b.post(t, "/api/bouts/"+bout+"/role-locks/approve", map[string]string{hnsoHeader: "logged-in"}, approve)
	token, _ := body["token"].(string)
	if resp.StatusCode != http.StatusOK || body["status"] != "locked" || body["official_name"] != "Ben" || token == "" {
		t.Fatalf("approval should lock Ben's device and mint a scoped token, got %d %v", resp.StatusCode, body)
	}
	if locks := b.pub.on("/bouts/" + bout + "/nso"); len(locks) != 1 {
		t.Fatalf("the lock should fan out once to NSO devices, got %+v", locks)
	}

	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	jam := b.command(t, sbo, bout, service.Command{Type: "start_jam"})
	resp, body = b.post(t, "/api/bouts/"+bout+"/commands", bearer(token),
		service.Command{Type: "set_lead", Period: jam.State.Period, Jam: jam.State.Jam, Value: yes})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Ben's scoped token should score for SK1, got %d %v", resp.StatusCode, body)
	}
	var actor, role string
	must(t, b.pool.QueryRow(context.Background(),
		`SELECT actor_name, actor_role FROM bout_events WHERE bout_id = $1 AND seq = 2`, bout).Scan(&actor, &role))
	if actor != "Ben" || role != "sk1" {
		t.Fatalf("the audit log should credit Ben as SK1, got %q %q", actor, role)
	}
}

// Story: the SBO laptop dies mid-jam; the Head NSO clicks Transfer Master Clock to a spare laptop, and the old laptop's taps are fenced out.
func TestTransferMasterClockFencesTheStaleSBOLaptop(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	oldLaptop := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	b.command(t, oldLaptop, bout, service.Command{Type: "start_jam"})

	_, err := b.svc.RequestRole(context.Background(), bout, service.RoleRequest{Role: "sbo", DeviceID: "laptop-spare", OfficialName: "Alex", JoinPIN: joinPIN})
	must(t, err)
	resp, body := b.post(t, "/api/bouts/"+bout+"/role-locks/approve", map[string]string{hnsoHeader: "logged-in"},
		map[string]string{"role": "sbo", "device_id": "laptop-spare"})
	if resp.StatusCode != http.StatusOK || body["lease_epoch"].(float64) < 3 {
		t.Fatalf("transfer should bump lease_epoch past the old lease, got %d %v", resp.StatusCode, body)
	}
	spareLaptop, _ := body["token"].(string)
	if revoked, _ := body["revoked_device_ids"].([]any); len(revoked) != 1 || revoked[0] != "laptop-alex" {
		t.Fatalf("transfer should revoke the old SBO laptop, got %v", body["revoked_device_ids"])
	}

	resp, body = b.post(t, "/api/bouts/"+bout+"/commands", bearer(oldLaptop), service.Command{Type: "end_jam"})
	if resp.StatusCode != http.StatusConflict || body["error"] != "stale_lease" {
		t.Fatalf("the stale lease_epoch must be rejected, got %d %v", resp.StatusCode, body)
	}
	if count, _ := b.eventCount(t, bout); count != 1 {
		t.Fatalf("a fenced tap must not commit, got %d events", count)
	}
	resp, body = b.post(t, "/api/bouts/"+bout+"/commands", bearer(spareLaptop), service.Command{Type: "end_jam"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the spare laptop should now hold the Master Clock, got %d %v", resp.StatusCode, body)
	}
}

// Story: a phone that never got HNSO approval, or that tampers with its token, cannot write to any bout.
func TestUnapprovedOrTamperedTokensCannotCommand(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	other := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")

	_, err := b.svc.RequestRole(context.Background(), bout, service.RoleRequest{Role: "pbt", DeviceID: "phone-pending", OfficialName: "Pat", JoinPIN: joinPIN})
	must(t, err)
	if resp, _ := b.post(t, "/api/bouts/"+bout+"/commands", bearer(""), service.Command{Type: "start_jam"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a pending device has no token and must be refused, got %d", resp.StatusCode)
	}
	parts := strings.Split(sbo, ".")
	tampered := parts[0] + "." + strings.ToUpper(parts[1][:4]) + parts[1][4:] + "." + parts[2]
	if resp, _ := b.post(t, "/api/bouts/"+bout+"/commands", bearer(tampered), service.Command{Type: "start_jam"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a tampered token must be refused, got %d", resp.StatusCode)
	}
	if resp, _ := b.post(t, "/api/bouts/"+other+"/commands", bearer(sbo), service.Command{Type: "start_jam"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a token is scoped to one bout, got %d", resp.StatusCode)
	}
	if count, _ := b.eventCount(t, bout); count != 0 {
		t.Fatalf("refused commands must not commit, got %d events", count)
	}
}
