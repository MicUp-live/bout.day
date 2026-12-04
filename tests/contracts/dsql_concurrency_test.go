package contracts

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"jamline/internal/service"
	"jamline/internal/store/dsql"
)

type nsoStation struct {
	sbo, sk1, sk2, pbt string
	jam                service.CommandResult
}

func openJam(t *testing.T, b *backend, bout string) nsoStation {
	t.Helper()
	s := nsoStation{
		sbo: b.lockRole(t, bout, "sbo", "laptop-sbo", "Alex"),
		sk1: b.lockRole(t, bout, "sk1", "phone-sk1", "Ben"),
		sk2: b.lockRole(t, bout, "sk2", "phone-sk2", "Cy"),
		pbt: b.lockRole(t, bout, "pbt", "tablet-pbt", "Dee"),
	}
	s.jam = b.command(t, s.sbo, bout, service.Command{Type: "start_jam"})
	return s
}

// Each scorekeeper call names the trip it leaves, so concurrent SK taps commute: a trip already advanced is a no-op.
func scorekeeperTaps(s nsoStation) []service.Command {
	var taps []service.Command
	for trip := 1; trip <= 5; trip++ {
		taps = append(taps, service.Command{Type: "advance_trip", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Trip: trip})
	}
	return taps
}

type outcome struct {
	mu          sync.Mutex
	errs        []error
	unrecovered int
}

func (o *outcome) record(err error) {
	if err == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.errs = append(o.errs, err)
	if dsql.IsSerializationFailure(err) {
		o.unrecovered++
	}
}

// Story: twelve NSOs hammer one bout while three other tracks run simultaneously and the Head NSO transfers the Master Clock mid-storm;
// every tap commits after bounded 40001 retries, each bout keeps a dense event log, and the replaced SBO laptop is fenced out.
func TestTwelveNSOsOnOneBoutAndThreeSimultaneousBoutsCommitWithoutUnrecoveredConflicts(t *testing.T) {
	b := newBackend(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	hot := b.newBout(t)
	tracks := []string{b.newBout(t), b.newBout(t), b.newBout(t)}
	stations := map[string]nsoStation{hot: openJam(t, b, hot)}
	for _, bout := range tracks {
		stations[bout] = openJam(t, b, bout)
	}
	_, err := b.svc.RequestRole(ctx, hot, service.RoleRequest{Role: "sbo", DeviceID: "laptop-spare", OfficialName: "Alex", JoinPIN: joinPIN})
	must(t, err)

	var res outcome
	var wg sync.WaitGroup
	start := make(chan struct{})
	commandsPerBout := map[string]int{}
	run := func(bout, token string, taps []service.Command) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for _, cmd := range taps {
				_, err := b.svc.ApplyCommand(ctx, token, bout, randomID(), cmd)
				res.record(err)
			}
		}()
	}
	boxTrip := func(bout, token, team, skater string) {
		commandsPerBout[bout] += 5
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			seat, err := b.svc.ApplyCommand(ctx, token, bout, randomID(),
				service.Command{Type: "start_box_trip", Team: team, SkaterID: skater, Penalties: 1})
			res.record(err)
			if err != nil {
				return
			}
			for _, cmd := range []service.Command{
				{Type: "add_box_trip_penalty", BoxTripID: seat.BoxTripID},
				{Type: "set_box_trip_timing_stopped", BoxTripID: seat.BoxTripID, Value: yes},
				{Type: "set_box_trip_timing_stopped", BoxTripID: seat.BoxTripID, Value: no},
				{Type: "end_box_trip", BoxTripID: seat.BoxTripID},
			} {
				_, err := b.svc.ApplyCommand(ctx, token, bout, randomID(), cmd)
				res.record(err)
			}
		}()
	}
	scorekeeper := func(bout, token string) {
		commandsPerBout[bout] += 5
		run(bout, token, scorekeeperTaps(stations[bout]))
	}

	hs := stations[hot]
	for _, skater := range []string{"H1", "H2", "H3"} {
		boxTrip(hot, hs.pbt, "home", skater)
	}
	for _, skater := range []string{"A1", "A2", "A3"} {
		boxTrip(hot, hs.pbt, "away", skater)
	}
	for range 3 {
		scorekeeper(hot, hs.sk1)
		scorekeeper(hot, hs.sk2)
	}
	for _, bout := range tracks {
		s := stations[bout]
		boxTrip(bout, s.pbt, "home", "H1")
		boxTrip(bout, s.pbt, "away", "A1")
		scorekeeper(bout, s.sk1)
		scorekeeper(bout, s.sk2)
	}
	var spare service.Approval
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		var err error
		spare, err = b.svc.ApproveRole(ctx, hot, "sbo", "laptop-spare")
		res.record(err)
	}()

	close(start)
	wg.Wait()

	if res.unrecovered != 0 || len(res.errs) != 0 {
		t.Fatalf("every tap should commit; %d unrecovered 40001 of %d errors: %v", res.unrecovered, len(res.errs), res.errs)
	}
	if b.repo.ConflictRetries() == 0 {
		t.Fatal("twelve writers on one bout should have exercised the 40001 retry path")
	}
	t.Logf("recovered %d SQLSTATE 40001 conflicts", b.repo.ConflictRetries())

	for bout, n := range commandsPerBout {
		count, maxSeq := b.eventCount(t, bout)
		if want := int64(n + 1); count != want || maxSeq != want {
			t.Fatalf("bout %s should hold a dense log of %d events, got count=%d max_seq=%d", bout, want, count, maxSeq)
		}
		var openTrips, homeTrips int
		must(t, b.pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE is_current) FROM box_trips WHERE bout_id = $1`, bout).Scan(&openTrips))
		must(t, b.pool.QueryRow(ctx, `SELECT COUNT(*) FROM scoring_trips WHERE bout_id = $1 AND team_id = 'home'`, bout).Scan(&homeTrips))
		if openTrips != 0 || homeTrips != 6 {
			t.Fatalf("bout %s projections should show every box trip ended and Home on trip 6, got open=%d home_trips=%d", bout, openTrips, homeTrips)
		}
	}

	if _, err := b.svc.ApplyCommand(ctx, hs.sbo, hot, randomID(), service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("the replaced SBO laptop's stale lease_epoch must be rejected, got %v", err)
	}
	if _, err := b.svc.ApplyCommand(ctx, spare.Token, hot, randomID(), service.Command{Type: "end_jam"}); err != nil {
		t.Fatalf("the spare laptop should hold the Master Clock after transfer: %v", err)
	}
}

// Story: an offline outbox and a manual retap race the same Idempotency-Key from one device; the command applies once.
func TestRacingDuplicateIdempotencyKeyAppliesOnce(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	key := randomID()
	cmd := service.Command{Type: "start_box_trip", Team: "home", SkaterID: "7", Penalties: 1}

	var wg sync.WaitGroup
	seqs := make([]int64, 8)
	errs := make([]error, 8)
	start := make(chan struct{})
	for i := range seqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, err := b.svc.ApplyCommand(context.Background(), s.pbt, bout, key, cmd)
			seqs[i], errs[i] = r.Seq, err
		}()
	}
	close(start)
	wg.Wait()
	for i := range seqs {
		if errs[i] != nil || seqs[i] != seqs[0] {
			t.Fatalf("every racer should get the single committed result, got seq=%d err=%v (first seq %d)", seqs[i], errs[i], seqs[0])
		}
	}
	if count, _ := b.eventCount(t, bout); count != 2 {
		t.Fatalf("the box trip should be seated once after start_jam, got %d events", count)
	}
}
