package contracts

import (
	"context"
	"testing"

	"jamline/internal/service"
)

type jamRow struct {
	lead, lost, calloff, injury, noInitial bool
	starPassTrip                           int
}

func (b *backend) jamScore(t *testing.T, bout, team string, period, jam int) (jamRow, bool) {
	t.Helper()
	var r jamRow
	err := b.pool.QueryRow(context.Background(), `SELECT lead, lost, calloff, injury, no_initial, star_pass_trip FROM jam_scores
		WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`, bout, period, jam, team).
		Scan(&r.lead, &r.lost, &r.calloff, &r.injury, &r.noInitial, &r.starPassTrip)
	if err != nil {
		return jamRow{}, false
	}
	return r, true
}

func (b *backend) clockRunning(t *testing.T, bout, clock string) bool {
	t.Helper()
	var running bool
	must(t, b.pool.QueryRow(context.Background(), `SELECT running FROM bout_clocks WHERE bout_id = $1 AND clock_type = $2`, bout, clock).
		Scan(&running))
	return running
}

// Story: the Home jammer calls the jam off with a skater in the box; the stats tables, the clocks, and the box seat all
// reflect the jam ending in the same commit, not just the row the scorekeeper touched.
func TestCalloffEndingTheJamReconcilesClocksScoresAndTheBox(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	p, j := s.jam.State.Period, s.jam.State.Jam
	seat := b.command(t, s.pbt, bout, service.Command{Type: "start_box_trip", Team: "away", SkaterID: "9", Penalties: 1})
	b.command(t, s.sk1, bout, service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	b.command(t, s.sk1, bout, service.Command{Type: "advance_trip", Period: p, Jam: j, Trip: 1})
	b.command(t, s.sk1, bout, service.Command{Type: "set_trip_score", Period: p, Jam: j, Trip: 2, Points: service.TripPoints{BeforeStarPass: 4}})
	ended := b.command(t, s.sk1, bout, service.Command{Type: "set_calloff", Period: p, Jam: j, Value: yes})

	if ended.State.JamClock.Running || b.clockRunning(t, bout, "jam") || !b.clockRunning(t, bout, "lineup") {
		t.Fatalf("the call-off should stop the jam clock and start lineup in bout_clocks, got %+v", ended.State.JamClock)
	}
	if row, ok := b.jamScore(t, bout, "home", p, j); !ok || !row.lead || !row.calloff || row.noInitial {
		t.Fatalf("jam_scores should record Home lead and call-off, got %+v found=%v", row, ok)
	}
	var points, before int
	must(t, b.pool.QueryRow(context.Background(), `SELECT points, before_star_pass FROM scoring_trips
		WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = 'home' AND trip_no = 2`, bout, p, j).Scan(&points, &before))
	if points != 4 || before != 4 {
		t.Fatalf("the scoring trip should carry 4 points before the star pass, got %d/%d", points, before)
	}
	var running bool
	var endedInJam int
	must(t, b.pool.QueryRow(context.Background(), `SELECT clock_running, COALESCE(ended_in_jam, 0) FROM box_trips WHERE bout_id = $1 AND box_trip_id = $2`,
		bout, seat.BoxTripID).Scan(&running, &endedInJam))
	if running || endedInJam != 0 {
		t.Fatalf("the seated skater's box clock should stop with the jam and the trip stay open, got running=%v ended_in_jam=%d", running, endedInJam)
	}
	if ended.State.Teams.Home.Jam == nil || !ended.State.Teams.Home.Jam.Calloff || ended.State.Teams.Home.Jam.Points != 4 ||
		len(ended.State.Teams.Away.Box) != 1 || ended.State.Teams.Away.Box[0].Running {
		t.Fatalf("the published state should carry the team jam and box detail, got %+v", ended.State.Teams)
	}
}

// Story: the SBO started a jam by mistake and taps Undo; the jam, its scoresheet rows, and the clocks all roll back together.
func TestClockUndoRollsTheJamOutOfEveryProjection(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	p, j := s.jam.State.Period, s.jam.State.Jam
	b.command(t, s.sk2, bout, service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	if _, ok := b.jamScore(t, bout, "away", p, j); !ok {
		t.Fatal("setting lead should project the jam score row")
	}
	undone := b.command(t, s.sbo, bout, service.Command{Type: "clock_undo"})
	if undone.State.Jam != j-1 || b.clockRunning(t, bout, "jam") {
		t.Fatalf("undo should put the bout back before the jam, got jam %d", undone.State.Jam)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM jam_scores WHERE bout_id = $1 AND jam_no = $2`, bout, j); n != 0 {
		t.Fatalf("the undone jam's score rows should be deleted, got %d", n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM scoring_trips WHERE bout_id = $1 AND jam_no = $2`, bout, j); n != 0 {
		t.Fatalf("the undone jam's scoring trips should be deleted, got %d", n)
	}
}

// Story: the Head NSO loads both rosters, PLT1 records the lineup and a penalty, PBT seats the penalized blocker, and an
// injured skater sits out; the statsbook tables hold every one of those facts.
func TestRosterLineupPenaltyAndInjuryPersistForTheStatsbook(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	hnso := b.lockRole(t, bout, "hnso", "laptop-hnso", "Hana")
	plt1 := b.lockRole(t, bout, "plt1", "phone-plt1", "Pia")
	roster := func(prefix string) []service.RosterSkater {
		var r []service.RosterSkater
		for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
			r = append(r, service.RosterSkater{ID: prefix + n, Number: n, Name: "Skater " + n, Captain: n == "1"})
		}
		return r
	}
	b.command(t, hnso, bout, service.Command{Type: "set_team_roster", Team: "home", Roster: roster("h")})
	b.command(t, hnso, bout, service.Command{Type: "set_team_roster", Team: "away", Roster: roster("a")})
	s := openJam(t, b, bout)
	p, j := s.jam.State.Period, s.jam.State.Jam
	b.command(t, plt1, bout, service.Command{Type: "set_jam_lineup", Period: p, Jam: j,
		Lineup: &service.Lineup{Jammer: "h1", Pivot: "h2", Blockers: []string{"h3", "h4", "h5"}}})
	penalty := b.command(t, plt1, bout, service.Command{Type: "record_penalty", Period: p, Jam: j, SkaterID: "h3", Code: "X"})
	b.command(t, plt1, bout, service.Command{Type: "record_skater_injury", Period: p, Jam: j, SkaterID: "h4", Value: yes})

	if n := b.count(t, `SELECT COUNT(*) FROM bout_skaters WHERE bout_id = $1`, bout); n != 16 {
		t.Fatalf("both 8-skater rosters should persist, got %d rows", n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM fieldings WHERE bout_id = $1 AND team_id = 'home' AND jam_no = $2`, bout, j); n != 5 {
		t.Fatalf("the Home lineup should persist jammer, pivot and three blockers, got %d", n)
	}
	var code, role string
	must(t, b.pool.QueryRow(context.Background(), `SELECT code, role FROM bout_penalties WHERE bout_id = $1 AND team_id = 'home' AND penalty_id = $2`,
		bout, penalty.PenaltyID).Scan(&code, &role))
	if code != "X" || role != "blocker" {
		t.Fatalf("the penalty should persist its code and the skater's role, got %q %q", code, role)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM bout_skaters WHERE bout_id = $1 AND skater_id = 'h4' AND (injury_sit_out > 0 OR period_injuries > 0)`, bout); n != 1 {
		t.Fatal("the injured skater's sit-out should persist")
	}
}

func (b *backend) playAdvances(t *testing.T, s nsoStation, bout string, trips int) {
	t.Helper()
	for trip := 1; trip <= trips; trip++ {
		b.command(t, s.sk1, bout, service.Command{Type: "advance_trip", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Trip: trip})
	}
}

// Story: late in a long bout every tap would replay hundreds of events; checkpoints every 25 commits bound that work, so
// commands and catch-up keep working even once the early history is unreachable.
func TestCheckpointsBoundReplayForCommandsAndCatchUp(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	b.playAdvances(t, s, bout, 59)
	if n := b.count(t, `SELECT COUNT(*) FROM bout_clock_snapshots WHERE bout_id = $1 AND snapshot_seq IN (25, 50)`, bout); n != 2 {
		t.Fatalf("checkpoints should land at seq 25 and 50, got %d", n)
	}
	_, err := b.pool.Exec(context.Background(), `DELETE FROM bout_events WHERE bout_id = $1 AND seq < 50`, bout)
	must(t, err)

	next := b.command(t, s.sk1, bout, service.Command{Type: "advance_trip", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Trip: 60})
	if next.Seq != 61 || next.State.Teams.Home.Jam == nil || len(next.State.Teams.Home.Jam.Trips) != 61 {
		t.Fatalf("a command should resume from the seq-50 checkpoint, got seq %d %+v", next.Seq, next.State.Teams.Home.Jam)
	}
	var page service.EventPage
	getWith(t, b, "/api/bouts/"+bout+"/events?after_seq=55", map[string]string{"Authorization": "Bearer " + s.sk1}, &page)
	if len(page.Events) != 6 || page.Events[0].Seq != 56 || page.LatestSeq != 61 ||
		len(page.Events[5].State.Teams.Home.Jam.Trips) != 61 {
		t.Fatalf("catch-up should rebuild each event's state from the checkpoint, got %d events, latest %d", len(page.Events), page.LatestSeq)
	}
}

// Story: a checkpoint written by an older engine no longer decodes; the bout falls back to the full event log instead of
// refusing every tap.
func TestUnreadableCheckpointFallsBackToFullReplay(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	b.playAdvances(t, s, bout, 25)
	_, err := b.pool.Exec(context.Background(), `UPDATE bout_clock_snapshots SET jam_state_json = '{"version":0}' WHERE bout_id = $1`, bout)
	must(t, err)
	next := b.command(t, s.sk1, bout, service.Command{Type: "advance_trip", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Trip: 26})
	if next.Seq != 27 || len(next.State.Teams.Home.Jam.Trips) != 27 {
		t.Fatalf("the command should succeed from a full replay, got seq %d", next.Seq)
	}
}
