package contracts

import (
	"net/http"
	"slices"
	"testing"

	"jamline/internal/service"
)

func newSponsor(t *testing.T, o *owner, name string) string {
	t.Helper()
	var up service.PresignedPost
	o.into(o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}), &up)
	var sp service.SponsorView
	o.into(o.post("/api/sponsors", map[string]any{"name": name, "tier": "banner", "asset_key": up.AssetKey}), &sp)
	return sp.SponsorID
}

func boutSponsors(t *testing.T, o *owner, boutID string) []string {
	t.Helper()
	var v service.BoutView
	o.into(o.get("/api/bouts/"+boutID), &v)
	return v.SponsorIDs
}

// Story: a sponsor picked twice anywhere in the list is kept once at its first position on create, edit, and the
// sponsor-only update, instead of tripping the bout_sponsors primary key into a 500.
func TestRepeatedSponsorIDsAreKeptOnceInCallerOrder(t *testing.T) {
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = &fakeObjects{} })
	o := b.newOwner(t)
	sp1, sp2, sp3 := newSponsor(t, o, "Wheel Co"), newSponsor(t, o, "Rink Coffee"), newSponsor(t, o, "Derby Gear")

	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"sponsor_ids": []string{sp2, sp1, sp2, sp1}}), &bout)
	if got := boutSponsors(t, o, bout.ID); !slices.Equal(got, []string{sp2, sp1}) {
		t.Fatalf("create must keep first occurrences in order, got %v", got)
	}

	var updated service.BoutView
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"title": "Edited",
		"sponsor_ids": []string{sp1, sp3, sp1, sp2, sp3}}), &updated)
	if want := []string{sp1, sp3, sp2}; !slices.Equal(updated.SponsorIDs, want) || !slices.Equal(boutSponsors(t, o, bout.ID), want) {
		t.Fatalf("update must keep first occurrences in order, got %v / %v", updated.SponsorIDs, boutSponsors(t, o, bout.ID))
	}

	var set struct {
		SponsorIDs []string `json:"sponsor_ids"`
	}
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID+"/sponsors", nil, map[string]any{"sponsor_ids": []string{sp3, sp2, sp3}}), &set)
	if want := []string{sp3, sp2}; !slices.Equal(set.SponsorIDs, want) || !slices.Equal(boutSponsors(t, o, bout.ID), want) {
		t.Fatalf("set sponsors must keep first occurrences in order, got %v / %v", set.SponsorIDs, boutSponsors(t, o, bout.ID))
	}
}
