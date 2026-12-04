package contracts

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"sync"
	"testing"

	"jamline/internal/service"
)

// Story: three bouts run on the same evening; in each, seven stations tap at once while the Head NSO hands the
// master clock to a spare laptop. Every command lands exactly once under repeatable-read retries, bouts never see each
// other's rows, the projection matches what the stations did, and the old laptop is fenced with LEASE_STALE.
func TestConcurrentStationsAcrossBoutsCommitExactlyOnce(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	for i := range 3 {
		bout := o.newBout(t)
		c := o.fullCrew(t, bout)
		b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
		t.Run("bout"+strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			storm(t, b, o, bout, c)
		})
	}
}

func storm(t *testing.T, b *backend, o *owner, bout service.BoutView, c crew) {
	home, away := o.home, o.away
	sk := func(team service.TeamView, n string) string {
		for _, s := range team.Skaters {
			if s.Number == n {
				return s.ID
			}
		}
		return ""
	}
	type step struct {
		token string
		cmds  []service.Command
	}
	steps := []step{
		{c.sk1, []service.Command{{Type: "set_lead", Period: 1, Jam: 1, Value: yes}, {Type: "advance_trip", Period: 1, Jam: 1, Trip: 1}}},
		{c.sk2, []service.Command{{Type: "set_lost", Period: 1, Jam: 1, Value: yes}}},
		{c.plt1, []service.Command{{Type: "set_jam_lineup", Period: 1, Jam: 1, Lineup: &service.Lineup{Jammer: sk(home, "12"), Blockers: []string{sk(home, "7")}}}}},
		{c.plt2, []service.Command{{Type: "set_jam_lineup", Period: 1, Jam: 1, Lineup: &service.Lineup{Jammer: sk(away, "9"), Blockers: []string{sk(away, "3")}}}}},
		{c.pt, []service.Command{{Type: "record_penalty", Team: "home", Period: 1, Jam: 1, SkaterID: sk(home, "21"), Code: "B"}}},
		{c.pt, []service.Command{{Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: sk(away, "17"), Code: "M"}}},
		{c.pbt, []service.Command{{Type: "start_box_trip", Team: "away", SkaterID: sk(away, "17"), Penalties: 1}}},
		{c.pbt, []service.Command{{Type: "start_box_trip", Team: "home", SkaterID: sk(home, "21"), Penalties: 1}}},
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for _, s := range steps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, cmd := range s.cmds {
				if err := b.commandErr(s.token, bout.ID, cmd); err != nil {
					errs <- errors.Join(errors.New(cmd.Type), err)
				}
			}
		}()
	}
	var spare string
	sess := o.session(t)
	wg.Add(1)
	go func() {
		defer wg.Done()
		var err error
		if spare, err = transfer(b, sess, bout); err != nil {
			errs <- err
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if err := b.commandErr(c.sbo, bout.ID, service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("old master clock must be LEASE_STALE, got %v", err)
	}
	b.command(t, spare, bout.ID, service.Command{Type: "end_jam"})
	want := map[string]int{
		`SELECT COUNT(*) FROM penalties WHERE bout_id = $1`:                                       2,
		`SELECT COUNT(*) FROM box_trips WHERE bout_id = $1`:                                       2,
		`SELECT COUNT(*) FROM fieldings WHERE bout_id = $1`:                                       4,
		`SELECT COUNT(*) FROM jam_teams WHERE bout_id = $1 AND (lead OR lost_lead)`:               2,
		`SELECT COUNT(*) FROM bout_events WHERE bout_id = $1 AND event_type <> 'set_team_roster'`: 11,
	}
	for q, n := range want {
		if got := b.count(t, q, bout.ID); got != n {
			t.Fatalf("%s = %d, want %d", q, got, n)
		}
	}
}

// transfer is Transfer Master Clock through the service so it can run beside the storm without testing.T.
func transfer(b *backend, sess service.Session, bout service.BoutView) (string, error) {
	ctx := context.Background()
	req, err := b.svc.RequestRole(ctx, bout.ID, service.RoleRequest{Role: "sbo", DeviceID: "laptop-spare", OfficialName: "Spare", JoinPIN: bout.JoinPIN})
	if err != nil {
		return "", err
	}
	if _, err := b.svc.ApproveRole(ctx, sess, bout.ID, req.RequestID); err != nil {
		return "", err
	}
	st, err := b.svc.PollRoleRequest(ctx, bout.ID, req.RequestID, req.ClaimSecret)
	return st.Token, err
}

func (o *owner) session(t *testing.T) service.Session {
	t.Helper()
	u, err := url.Parse(o.b.api.URL)
	must(t, err)
	for _, c := range o.http.Jar.Cookies(u) {
		if c.Name == service.SessionCookie {
			sess, err := o.b.svc.VerifySession(c.Value)
			must(t, err)
			return sess
		}
	}
	t.Fatal("owner has no session cookie")
	return service.Session{}
}
