package contracts

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"jamline/internal/service"
)

// Story: an hnso token lives 12 hours, but removing a Co-HNSO ends that person's access at once on every token-gated
// path, while the owner and the remaining Co-HNSO keep working.
func TestRemovedCoHNSOTokenStopsWorkingImmediately(t *testing.T) {
	b := newBackend(t)
	owner, removed, kept := b.newOwner(t), b.newOwner(t), b.newOwner(t)
	bout := owner.newBout(t)
	var added service.CoHNSOView
	owner.into(owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": removed.email}), &added)
	owner.into(owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": kept.email}), &service.CoHNSOView{})
	tokens := map[string]string{"owner": owner.hnsoToken(t, bout), "removed": removed.hnsoToken(t, bout), "kept": kept.hnsoToken(t, bout)}

	ctx := context.Background()
	for name, token := range tokens {
		if _, err := b.svc.NSOSnapshot(ctx, token, bout.ID); err != nil {
			t.Fatalf("%s must read the snapshot before any removal: %v", name, err)
		}
	}
	b.command(t, tokens["removed"], bout.ID, service.Command{Type: "start_jam"})

	if r := owner.do(http.MethodDelete, "/api/bouts/"+bout.ID+"/co-hnsos/"+added.UserID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("owner must remove the co-HNSO, got %d %s", r.status, r.raw)
	}

	if err := b.commandErr(tokens["removed"], bout.ID, service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("a removed co-HNSO's token must not issue commands, got %v", err)
	}
	if _, err := b.svc.NSOSnapshot(ctx, tokens["removed"], bout.ID); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("a removed co-HNSO's token must not read nso-snapshot, got %v", err)
	}
	if _, err := b.svc.EventsAfter(ctx, tokens["removed"], bout.ID, 0); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("a removed co-HNSO's token must not read events, got %v", err)
	}
	dev := b.browser(t)
	if r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", bearer(tokens["removed"]), nil); r.status != http.StatusUnauthorized || r.code() != "INVALID_TOKEN" {
		t.Fatalf("over HTTP the removed token is a 401 INVALID_TOKEN, got %d %s", r.status, r.raw)
	}

	b.command(t, tokens["kept"], bout.ID, service.Command{Type: "end_jam"})
	for _, name := range []string{"owner", "kept"} {
		if _, err := b.svc.NSOSnapshot(ctx, tokens[name], bout.ID); err != nil {
			t.Fatalf("%s must keep reading after another co-HNSO is removed: %v", name, err)
		}
		if _, err := b.svc.EventsAfter(ctx, tokens[name], bout.ID, 0); err != nil {
			t.Fatalf("%s must keep reading events: %v", name, err)
		}
	}
	b.command(t, tokens["owner"], bout.ID, service.Command{Type: "start_jam"})
}

// Story: a Co-HNSO who leaves a bout on their own loses the token the same way.
func TestCoHNSOWhoLeavesLosesTheirToken(t *testing.T) {
	b := newBackend(t)
	owner, co := b.newOwner(t), b.newOwner(t)
	bout := owner.newBout(t)
	var added service.CoHNSOView
	owner.into(owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": co.email}), &added)
	token := co.hnsoToken(t, bout)
	if r := co.do(http.MethodDelete, "/api/bouts/"+bout.ID+"/co-hnsos/"+added.UserID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("a co-HNSO may leave a bout, got %d %s", r.status, r.raw)
	}
	if _, err := b.svc.NSOSnapshot(context.Background(), token, bout.ID); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("the token of a co-HNSO who left must stop working, got %v", err)
	}
}
