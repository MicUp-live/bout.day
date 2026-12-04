package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"jamline/internal/service"
	"jamline/internal/statsbook"
)

// blankTemplate stands in for the WFTDA workbook: same sheet names, empty cells, so the test pins JamLine's cell
// addresses rather than WFTDA formatting.
func blankTemplate(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	for _, s := range []string{"IGRF", "Score", "Penalties", "Lineups", "Penalty Box"} {
		_, err := f.NewSheet(s)
		must(t, err)
	}
	var buf bytes.Buffer
	must(t, f.Write(&buf))
	return buf.Bytes()
}

type memObjects struct {
	puts map[string][]byte
	fail error
}

func (m *memObjects) PutObject(_ context.Context, bucket, key, contentType string, body []byte) error {
	if m.fail != nil {
		return m.fail
	}
	if !strings.HasSuffix(contentType, "spreadsheetml.sheet") {
		return errors.New("wrong content type " + contentType)
	}
	m.puts[bucket+"/"+key] = body
	return nil
}

// Story: a one-period bout with a star pass and a fouled-out blocker is finalized; the worker fills the StatsBook's
// IGRF (venue, teams, rosters, claimed officials), Score (jam, jammer, lead, trips, SP row), Lineups, and Penalties
// (codes, jam numbers, FO; skaters in WFTDA character order), stores it under statsbooks/{bout_id}/, and the owner's export flips to ready.
func TestStatsbookWorkerFillsTheWFTDAWorkbook(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now, c.Objects = clock.Now, &fakeObjects{} })
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "venue": "Rink 9",
		"event_date": "2026-12-05", "title": "Winter Clash", "sanctioning_body": "WFTDA",
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000}}), &bout)
	c := o.fullCrew(t, bout)
	h, a := func(n string) string { return o.skater(o.home, n) }, func(n string) string { return o.skater(o.away, n) }

	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.plt1, bout.ID, service.Command{Type: "set_jam_lineup", Period: 1, Jam: 1, Lineup: &service.Lineup{Jammer: h("12"), Pivot: h("7"), Blockers: []string{h("21"), h("33")}}})
	b.command(t, c.plt2, bout.ID, service.Command{Type: "set_jam_lineup", Period: 1, Jam: 1, Lineup: &service.Lineup{Jammer: a("9"), Blockers: []string{a("3")}}})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: 1, Jam: 1, Value: yes})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 4}})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 2})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "record_star_pass", Period: 1, Jam: 1, Trip: 3})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 3, Points: service.TripPoints{AfterStarPass: 3}})
	for _, code := range []string{"B", "C", "D", "E", "F", "G", "H"} {
		b.command(t, c.pt, bout.ID, service.Command{Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: a("55"), Code: code})
	}
	clock.advance(70 * time.Second)
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != 200 {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}

	objs := &memObjects{puts: map[string][]byte{}}
	w := &statsbook.Worker{Service: b.svc, Objects: objs, Bucket: "books", Template: blankTemplate(t)}
	must(t, w.Export(context.Background(), bout.ID))
	key := "books/statsbooks/" + bout.ID + "/STATS-2026-12-05_HomeRollers_vs_AwayJammers.xlsx"
	xlsx, ok := objs.puts[key]
	if !ok {
		t.Fatalf("stored keys %v", keys(objs.puts))
	}
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	must(t, err)
	want := map[string]string{
		"IGRF!B3": "Rink 9", "IGRF!B5": "Winter Clash", "IGRF!B11": "Home Rollers", "IGRF!I11": "Away Jammers",
		"IGRF!B14": "12", "IGRF!C14": "Ada", "IGRF!I14": "17", "IGRF!J14": "Hal",
		"IGRF!A61": "ScoreBoard Operator", "IGRF!C61": "Alex", "Score!L1": "Ben", "Penalties!N1": "Fin",
		"Score!A4": "1", "Score!B4": "12", "Score!D4": "X", "Score!H4": "4", "Score!A5": "SP", "Score!B5": "7", "Score!I5": "3",
		"Score!T4": "1", "Score!U4": "9", "Score!T5": "SP*", "Score!Z4": "X",
		"Lineups!G4": "7", "Lineups!K4": "21", "Lineups!O4": "33", "Lineups!B5": "X", "Lineups!G5": "12",
		"Lineups!AB4": "X", "Lineups!AK4": "3",
		"Penalties!Q8": "B", "Penalties!Q9": "1", "Penalties!W8": "H", "Penalties!Z8": "FO", "Penalties!Z9": "1",
	}
	for ref, v := range want {
		sheet, cell, _ := strings.Cut(ref, "!")
		got, err := f.GetCellValue(sheet, cell)
		must(t, err)
		if got != v {
			t.Errorf("%s = %q, want %q", ref, got, v)
		}
	}
	if props, err := f.GetDocProps(); err != nil || props.Subject != "WFTDA" {
		t.Errorf("sanctioning body must ride in the document subject: %+v %v", props, err)
	}
	var st service.StatsbookStatus
	o.into(o.get("/api/bouts/"+bout.ID+"/statsbook"), &st)
	if st.Status != "ready" {
		t.Fatalf("export status %+v", st)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Story: SQS delivers StatsBook jobs; a storage blip is reported back for redelivery (DLQ after three receives), while a
// malformed message, an unfinished bout, or a deployment without the WFTDA template are dropped instead of looping.
func TestStatsbookWorkerRetriesOnlyTransientFailures(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	live := o.newBout(t)
	var final service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000}}), &final)
	sbo := o.claim(t, final, "sbo", "laptop", "Alex")
	b.command(t, sbo, final.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, final.ID, service.Command{Type: "end_jam"})
	if r := o.post("/api/bouts/"+final.ID+"/finalize", map[string]string{}); r.status != 200 {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}
	event := `{"Records":[{"messageId":"m1","body":"not json"},{"messageId":"m2","body":"{\"bout_id\":\"` + live.ID +
		`\"}"},{"messageId":"m3","body":"{\"bout_id\":\"` + final.ID + `\"}"}]}`
	w := &statsbook.Worker{Service: b.svc, Objects: &memObjects{fail: errors.New("s3 503")}, Bucket: "books", Template: blankTemplate(t)}
	out, err := w.HandleSQS(context.Background(), json.RawMessage(event))
	must(t, err)
	raw, _ := json.Marshal(out)
	if string(raw) != `{"batchItemFailures":[{"itemIdentifier":"m3"}]}` {
		t.Fatalf("only the storage failure should retry: %s", raw)
	}
	w.Template = nil
	out, err = w.HandleSQS(context.Background(), json.RawMessage(event))
	must(t, err)
	raw, _ = json.Marshal(out)
	if string(raw) != `{"batchItemFailures":[]}` {
		t.Fatalf("a missing template must not retry: %s", raw)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM statsbook_exports WHERE bout_id = $1 AND status = 'failed'`, final.ID); n != 1 {
		t.Fatal("a missing template must mark the export failed")
	}
}
