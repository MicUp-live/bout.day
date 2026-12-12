package contracts

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"jamline/internal/service"
	"jamline/internal/store/sqlite"
)

// Story: the dashboard lists every saved team with its roster, and every bout (own and shared as Co-HNSO) with its
// sponsors in the order the Head NSO chose; the lists come from batched reads yet match what one read per team or
// bout would have returned, on both the hosted database and the offline one.
func TestTeamAndBoutListingsKeepOrderAndScopeOnPostgres(t *testing.T) {
	assertTeamAndBoutListings(t, newBackend(t).svc)
}

func TestTeamAndBoutListingsKeepOrderAndScopeOnSQLite(t *testing.T) {
	ctx := context.Background()
	repo, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "jamline.db"))
	must(t, err)
	svc, err := service.New(service.Config{Repo: repo, Broadcaster: &recordingBroadcaster{}, TokenKey: []byte("0123456789abcdef0123456789abcdef")})
	must(t, err)
	assertTeamAndBoutListings(t, svc)
}

func assertTeamAndBoutListings(t *testing.T, svc *service.Service) {
	t.Helper()
	ctx := context.Background()
	register := func() service.Session {
		u, err := svc.Register(ctx, "list-"+randomID()[:12], "correct horse battery")
		must(t, err)
		return service.Session{UserID: u.ID}
	}
	alice, bob := register(), register()

	teams, err := svc.Teams(ctx, alice)
	must(t, err)
	bouts, err := svc.Bouts(ctx, alice)
	must(t, err)
	if teams == nil || len(teams) != 0 || bouts == nil || len(bouts) != 0 {
		t.Fatalf("an account with nothing saved must list empty, non-nil slices: %v %v", teams, bouts)
	}

	mkTeam := func(sess service.Session, name string, numbers ...string) service.TeamView {
		in := service.TeamInput{Name: name, ColorHex: "#112233"}
		for _, n := range numbers {
			in.Skaters = append(in.Skaters, service.SkaterInput{Number: n, Name: name + " " + n})
		}
		v, err := svc.CreateTeam(ctx, sess, in)
		must(t, err)
		return v
	}
	zebras := mkTeam(alice, "Zebras", "7", "10", "2")
	aces := mkTeam(alice, "Aces", "99", "5")
	bench := mkTeam(alice, "Bench", "0")
	empty := mkTeam(alice, "Empty Roster")
	other := mkTeam(bob, "Bob Team", "1", "2")
	otherAway := mkTeam(bob, "Bob Away", "3")

	teams, err = svc.Teams(ctx, alice)
	must(t, err)
	if got := teamNames(teams); !slices.Equal(got, []string{"Aces", "Bench", "Empty Roster", "Zebras"}) {
		t.Fatalf("teams must list by name and never include another owner's, got %v", got)
	}
	for i, want := range [][]string{{"5", "99"}, {"0"}, {}, {"10", "2", "7"}} {
		if got := skaterNumbers(teams[i]); !slices.Equal(got, want) {
			t.Fatalf("%s roster must list by number, want %v got %v", teams[i].Name, want, got)
		}
		for _, sk := range teams[i].Skaters {
			if sk.ID == "" {
				t.Fatalf("%s skater %s lost its id", teams[i].Name, sk.Name)
			}
		}
	}
	if bobTeams, err := svc.Teams(ctx, bob); err != nil || len(bobTeams) != 2 || bobTeams[0].ID != otherAway.ID || bobTeams[1].ID != other.ID || len(bobTeams[1].Skaters) != 2 {
		t.Fatalf("bob must see only his own teams and rosters, got %+v %v", bobTeams, err)
	}

	mkSponsor := func(sess service.Session, name string) string {
		sp, err := svc.UpsertSponsor(ctx, sess, service.SponsorInput{Name: name, Tier: "banner", AssetKey: "sponsors/" + sess.UserID + "/" + randomID()[:16] + ".png"})
		must(t, err)
		return sp.SponsorID
	}
	s1, s2, s3 := mkSponsor(alice, "One"), mkSponsor(alice, "Two"), mkSponsor(alice, "Three")
	sBob := mkSponsor(bob, "Bob's")
	mkBout := func(sess service.Session, home, away, title string, sponsors ...string) service.BoutView {
		v, err := svc.CreateBout(ctx, sess, service.BoutInput{HomeTeamID: home, AwayTeamID: away, Title: title, SponsorIDs: sponsors})
		must(t, err)
		return v
	}
	shared := mkBout(alice, zebras.ID, aces.ID, "Shared", s3, s1)
	plain := mkBout(alice, aces.ID, bench.ID, "Plain")
	tail := mkBout(alice, bench.ID, empty.ID, "Tail", s2)
	bobs := mkBout(bob, other.ID, otherAway.ID, "Bob's own", sBob)
	_, err = svc.AddBoutCoHNSO(ctx, alice, shared.ID, userName(t, svc, bob))
	must(t, err)

	want := map[string][]string{shared.ID: {s3, s1}, plain.ID: nil, tail.ID: {s2}}
	got := boutSponsorsByID(t, svc, alice, false)
	if len(got) != len(want) {
		t.Fatalf("alice must list her 3 bouts, got %v", got)
	}
	for id, sponsors := range want {
		if !slices.Equal(got[id], sponsors) {
			t.Fatalf("bout %s sponsors must keep chosen order %v, got %v", id, sponsors, got[id])
		}
	}

	bobList := boutSponsorsByID(t, svc, bob, true)
	if len(bobList) != 2 || !slices.Equal(bobList[shared.ID], []string{s3, s1}) || !slices.Equal(bobList[bobs.ID], []string{sBob}) {
		t.Fatalf("bob must see his bout and the shared one with the owner's sponsors in order, got %v", bobList)
	}
}

func teamNames(teams []service.TeamView) []string {
	names := make([]string, len(teams))
	for i, tv := range teams {
		names[i] = tv.Name
	}
	return names
}

func skaterNumbers(team service.TeamView) []string {
	nums := make([]string, len(team.Skaters))
	for i, sk := range team.Skaters {
		nums[i] = sk.Number
	}
	return nums
}

func boutSponsorsByID(t *testing.T, svc *service.Service, sess service.Session, wantShared bool) map[string][]string {
	t.Helper()
	list, err := svc.Bouts(context.Background(), sess)
	must(t, err)
	out := make(map[string][]string, len(list))
	for _, v := range list {
		if v.Shared && !wantShared {
			t.Fatalf("an owner's own listing must not mark %s shared", v.ID)
		}
		out[v.ID] = v.SponsorIDs
	}
	return out
}

func userName(t *testing.T, svc *service.Service, sess service.Session) string {
	t.Helper()
	u, err := svc.Me(context.Background(), sess)
	must(t, err)
	return u.Username
}
