package contracts

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jamline/internal/service"
)

// Story: a finished StatsBook download link is offered only while the export object is safely inside its 7-day S3
// lifetime; from 6.5 days on the Head NSO sees it as expired and can export again instead of getting a dead link.
func TestStatsbookDownloadLinkExpiresBeforeTheObjectDoes(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Statsbooks, c.Objects = clock.Now, &fakeQueue{}, &fakeObjects{}
	})
	o := b.newOwner(t)
	bout := o.newBout(t)
	key := "statsbooks/" + bout.ID + "/book.xlsx"
	for _, tc := range []struct {
		age     time.Duration
		expired bool
	}{
		{6 * 24 * time.Hour, false},
		{156*time.Hour - time.Minute, false},
		{156 * time.Hour, true},
		{8 * 24 * time.Hour, true},
	} {
		_, err := b.pool.Exec(context.Background(), `INSERT INTO statsbook_exports (bout_id, status, s3_key, updated_at) VALUES ($1, 'ready', $2, $3)
			ON CONFLICT (bout_id) DO UPDATE SET status = EXCLUDED.status, s3_key = EXCLUDED.s3_key, updated_at = EXCLUDED.updated_at`,
			bout.ID, key, clock.Now().Add(-tc.age))
		must(t, err)
		var st service.StatsbookStatus
		r := o.get("/api/bouts/" + bout.ID + "/statsbook")
		if r.status != http.StatusOK {
			t.Fatalf("statsbook status at %s: %d %s", tc.age, r.status, r.raw)
		}
		o.into(r, &st)
		if tc.expired && (st.Status != "expired" || st.URL != "") {
			t.Fatalf("export aged %s must be expired without a link, got %+v", tc.age, st)
		}
		if !tc.expired && (st.Status != "ready" || st.URL == "") {
			t.Fatalf("export aged %s must still offer a link, got %+v", tc.age, st)
		}
	}
}
