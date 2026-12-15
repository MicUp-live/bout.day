package contracts

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"jamline/internal/engine"
	"jamline/internal/localserver"
	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/store"
	"jamline/internal/wiring"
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
	// Mirror the WFTDA Score sheet Jam Total SUM formulas so clean-checkout CI evaluates Q/AJ totals without the gitignored template.
	for row := 4; row <= 83; row++ {
		must(t, f.SetCellFormula("Score", fmt.Sprintf("Q%d", row), fmt.Sprintf("SUM(H%d:P%d)", row, row)))
		must(t, f.SetCellFormula("Score", fmt.Sprintf("AJ%d", row), fmt.Sprintf("SUM(AA%d:AI%d)", row, row)))
	}
	var buf bytes.Buffer
	must(t, f.Write(&buf))
	return buf.Bytes()
}

func TestStatsbookTemplateRejectsUnknownLayout(t *testing.T) {
	if err := statsbook.ValidateTemplate(blankTemplate(t)); !errors.Is(err, statsbook.ErrUnsupportedTemplate) {
		t.Fatalf("expected an unsupported layout error, got %v", err)
	}
}

func TestStatsbookTemplateRejectsMacrosAndActiveContent(t *testing.T) {
	base := blankTemplate(t)
	mutateZip := func(t *testing.T, add map[string][]byte, replace map[string]func([]byte) []byte, dupName string) []byte {
		t.Helper()
		zr, err := zip.NewReader(bytes.NewReader(base), int64(len(base)))
		must(t, err)
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, f := range zr.File {
			rc, err := f.Open()
			must(t, err)
			var raw bytes.Buffer
			_, err = raw.ReadFrom(rc)
			must(t, err)
			must(t, rc.Close())
			body := raw.Bytes()
			if fn, ok := replace[f.Name]; ok {
				body = fn(body)
			}
			w, err := zw.Create(f.Name)
			must(t, err)
			_, err = w.Write(body)
			must(t, err)
			if dupName != "" && f.Name == dupName {
				w2, err := zw.Create(f.Name)
				must(t, err)
				_, err = w2.Write(body)
				must(t, err)
			}
		}
		for name, body := range add {
			w, err := zw.Create(name)
			must(t, err)
			_, err = w.Write(body)
			must(t, err)
		}
		must(t, zw.Close())
		return buf.Bytes()
	}

	for _, tc := range []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{
			name:    "vba project binary",
			data:    mutateZip(t, map[string][]byte{"xl/vbaProject.bin": []byte("vba")}, nil, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name:    "embedded ole object",
			data:    mutateZip(t, map[string][]byte{"xl/embeddings/oleObject1.bin": []byte("ole")}, nil, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name:    "activex control",
			data:    mutateZip(t, map[string][]byte{"xl/activeX/activeX1.xml": []byte("<ax/>")}, nil, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name: "macro-enabled content type",
			data: mutateZip(t, nil, map[string]func([]byte) []byte{
				"[Content_Types].xml": func(b []byte) []byte {
					return bytes.ReplaceAll(b,
						[]byte("application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"),
						[]byte("application/vnd.ms-excel.sheet.macroEnabled.main+xml"))
				},
			}, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name: "external file hyperlink relationship",
			data: mutateZip(t, map[string][]byte{
				"xl/worksheets/_rels/sheet1.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="file:///etc/passwd" TargetMode="External"/></Relationships>`),
			}, nil, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name:    "vml macro binding",
			data:    mutateZip(t, map[string][]byte{"xl/drawings/vmlDrawing99.vml": []byte(`<xml><x:ClientData><x:FmlaMacro>Module1.Run</x:FmlaMacro></x:ClientData></xml>`)}, nil, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name: "xlm auto_open defined name",
			data: mutateZip(t, nil, map[string]func([]byte) []byte{
				"xl/workbook.xml": func(b []byte) []byte {
					return bytes.Replace(b, []byte("</workbook>"),
						[]byte(`<definedNames><definedName name="_xlnm.Auto_Open">Sheet1!$A$1</definedName></definedNames></workbook>`), 1)
				},
			}, ""),
			wantErr: statsbook.ErrTemplateActiveContent,
		},
		{
			name:    "duplicate archive entry",
			data:    mutateZip(t, nil, nil, "xl/workbook.xml"),
			wantErr: statsbook.ErrUnsupportedTemplate,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := statsbook.ValidateTemplate(tc.data); !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateTemplate: got %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestStatsbookTemplateRejectsExistingBoutData(t *testing.T) {
	path := os.Getenv("JAMLINE_TEST_STATSBOOK_TEMPLATE")
	if path == "" {
		t.Skip("set JAMLINE_TEST_STATSBOOK_TEMPLATE to an official blank WFTDA workbook")
	}
	t.Setenv("STATSBOOK_TEMPLATE", path)
	data, err := statsbook.LoadTemplate()
	must(t, err)

	for _, tc := range []struct {
		name      string
		edit      func(*excelize.File) error
		wantError error
		worksheet string
	}{
		{"resaved workbook", func(f *excelize.File) error {
			return f.SetDocProps(&excelize.DocProperties{Title: "Local blank copy"})
		}, nil, ""},
		{"rostered skater", func(f *excelize.File) error {
			return f.SetCellValue("IGRF", "C14", "Example Skater")
		}, statsbook.ErrTemplateNotBlank, "IGRF"},
		{"official review", func(f *excelize.File) error {
			return f.SetCellValue("Official Reviews", "D10", "Previous bout")
		}, statsbook.ErrTemplateNotBlank, "Official Reviews"},
		{"changed workbook notes", func(f *excelize.File) error {
			return f.DeleteComment("Score", "B4")
		}, statsbook.ErrTemplateNotBlank, "Score"},
		{"moved score header", func(f *excelize.File) error {
			return f.SetCellValue("Score", "H3", "Unexpected header")
		}, statsbook.ErrUnsupportedTemplate, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := excelize.OpenReader(bytes.NewReader(data))
			must(t, err)
			defer f.Close()
			must(t, tc.edit(f))
			path := filepath.Join(t.TempDir(), "statsbook.xlsx")
			must(t, f.SaveAs(path))
			t.Setenv("STATSBOOK_TEMPLATE", path)
			_, err = statsbook.LoadTemplate()
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("load template: got %v, want %v", err, tc.wantError)
			}
			if tc.worksheet != "" && !strings.Contains(err.Error(), tc.worksheet) {
				t.Fatalf("error must identify worksheet %q: %v", tc.worksheet, err)
			}
		})
	}
}

func TestHeadNSOStatsbookTemplatesArePrivateAndReusable(t *testing.T) {
	const path = "/api/auth/statsbook-template"
	clock := newTestClock()
	q := &fakeQueue{}
	objects := &memObjects{puts: make(map[string][]byte), bucket: "books"}
	ownerBook := statsbookTemplateWithMarker(t, "owner")
	coBook := statsbookTemplateWithMarker(t, "co-hnso")
	b := newBackendWith(t, func(c *service.Config, h *service.HandlerConfig) {
		c.Now, c.Statsbooks, c.Objects = clock.Now, q, objects
		h.ValidateStatsbookTemplate = func(data []byte) error {
			if bytes.Equal(data, ownerBook) || bytes.Equal(data, coBook) {
				return nil
			}
			return statsbook.ErrTemplateNotBlank
		}
	})
	o, co := b.newOwner(t), b.newOwner(t)
	if r := b.browser(t).get(path); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous template access returned %d", r.status)
	}
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{
		"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000},
	}), &bout)
	base := "/api/bouts/" + bout.ID
	mustPostStatus(t, o, base+"/co-hnsos", map[string]string{"email": co.email}, http.StatusCreated)
	sbo := o.claim(t, bout, "sbo", "desk", "Alex")
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post(base+"/finalize", map[string]string{}); r.status != http.StatusOK || len(q.jobs) != 0 {
		t.Fatalf("finalize without a template: %d, jobs %v", r.status, q.jobs)
	}

	assertTemplateSaveRules(t, o, co, path, base, ownerBook, coBook)
	assertTemplatesSelectIndependentlyOnExport(t, b, o, co, q, objects, path, base)
}

func saveStatsbookTemplate(account *owner, path string, workbook []byte) response {
	return account.do(http.MethodPut, path, nil, map[string][]byte{"workbook": workbook})
}

func assertTemplateSaveRules(t *testing.T, o, co *owner, path, base string, ownerBook, coBook []byte) {
	t.Helper()
	if r := co.post(base+"/statsbook", map[string]string{}); r.code() != "STATSBOOK_TEMPLATE_REQUIRED" {
		t.Fatalf("Co-HNSO export when neither owner nor Co-HNSO has a template: %d %s", r.status, r.raw)
	}
	if r := saveStatsbookTemplate(o, path, ownerBook); r.status != http.StatusOK {
		t.Fatalf("save owner template: %d %s", r.status, r.raw)
	}
	assertTemplateConfigured(t, o, path, true)
	assertTemplateConfigured(t, co, path, false)
	if r := co.do(http.MethodPut, path, map[string]string{"Sec-Fetch-Site": "cross-site"}, map[string][]byte{"workbook": coBook}); r.status != http.StatusForbidden {
		t.Fatalf("cross-site template upload: %d %s", r.status, r.raw)
	}
	if r := saveStatsbookTemplate(co, path, coBook); r.status != http.StatusOK {
		t.Fatalf("save Co-HNSO template: %d %s", r.status, r.raw)
	}
	if r := saveStatsbookTemplate(co, path, []byte("previous bout")); r.code() != "INVALID_STATSBOOK_TEMPLATE" {
		t.Fatalf("invalid replacement: %d %s", r.status, r.raw)
	}
	assertTemplateConfigured(t, co, path, true)
}

func assertTemplatesSelectIndependentlyOnExport(t *testing.T, b *backend, o, co *owner, q *fakeQueue, objects *memObjects, path, base string) {
	t.Helper()
	mustPostStatus(t, o, base+"/statsbook", map[string]string{}, http.StatusAccepted)
	mustPostStatus(t, co, base+"/statsbook", map[string]string{}, http.StatusAccepted)
	if len(q.jobs) != 2 || q.jobs[0].UserID == q.jobs[1].UserID || q.jobs[0].RequestID == q.jobs[1].RequestID {
		t.Fatalf("requests must select independently: %+v", q.jobs)
	}
	worker := statsbook.Worker{Service: b.svc, Objects: objects, Bucket: "books"}
	must(t, worker.Export(context.Background(), q.jobs[1]))
	must(t, worker.Export(context.Background(), q.jobs[0]))
	assertExportTemplateMarker(t, co, objects, base, "co-hnso")
	mustPostStatus(t, o, base+"/statsbook", map[string]string{}, http.StatusAccepted)
	must(t, worker.Export(context.Background(), q.jobs[2]))
	assertExportTemplateMarker(t, co, objects, base, "owner")
	if r := co.do(http.MethodDelete, path, nil, nil); r.status != http.StatusOK {
		t.Fatalf("remove Co-HNSO template: %d %s", r.status, r.raw)
	}
	assertTemplateConfigured(t, co, path, false)
	assertTemplateConfigured(t, o, path, true)
	if _, exists := objects.puts["books/templates/"+q.jobs[1].UserID+"/statsbook.xlsx"]; exists {
		t.Fatalf("Co-HNSO template object was not deleted from object storage")
	}
	if _, exists := objects.puts["books/templates/"+q.jobs[0].UserID+"/statsbook.xlsx"]; !exists {
		t.Fatalf("owner template object should remain in object storage")
	}
}

func mustPostStatus(t *testing.T, account *owner, path string, body any, wantStatus int) {
	t.Helper()
	if r := account.post(path, body); r.status != wantStatus {
		t.Fatalf("POST %s: want %d, got %d %s", path, wantStatus, r.status, r.raw)
	}
}

func assertTemplateConfigured(t *testing.T, account *owner, path string, want bool) {
	t.Helper()
	r := account.get(path)
	if r.status != http.StatusOK || r.body["configured"] != want || r.body["workbook"] != nil {
		t.Fatalf("template status: %d %s", r.status, r.raw)
	}
}

func assertExportTemplateMarker(t *testing.T, co *owner, objects *memObjects, base, want string) {
	t.Helper()
	var status service.StatsbookStatus
	co.into(co.get(base+"/statsbook"), &status)
	key := strings.TrimSuffix(strings.TrimPrefix(status.URL, "https://private.example/"), "?sig")
	data := objects.puts["books/"+key]
	f, err := excelize.OpenReader(bytes.NewReader(data))
	must(t, err)
	defer f.Close()
	marker, err := f.GetCellValue("Sheet1", "A1")
	must(t, err)
	if marker != want {
		t.Fatalf("export used %q template, want %q", marker, want)
	}
}

func statsbookTemplateWithMarker(t *testing.T, marker string) []byte {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(blankTemplate(t)))
	must(t, err)
	defer f.Close()
	must(t, f.SetCellValue("Sheet1", "A1", marker))
	var buf bytes.Buffer
	must(t, f.Write(&buf))
	return buf.Bytes()
}

type memObjects struct {
	puts   map[string][]byte
	bucket string
	fail   error
}

func (m *memObjects) PutObject(_ context.Context, bucket, key, contentType string, body []byte) error {
	if m.fail != nil {
		return m.fail
	}
	if !strings.HasSuffix(contentType, "spreadsheetml.sheet") {
		return errors.New("wrong content type " + contentType)
	}
	m.puts[bucket+"/"+key] = append([]byte(nil), body...)
	return nil
}

func (m *memObjects) GetObject(_ context.Context, bucket, key string, maxBytes int64) ([]byte, error) {
	if m.fail != nil {
		return nil, m.fail
	}
	body, ok := m.puts[bucket+"/"+key]
	if !ok {
		return nil, os.ErrNotExist
	}
	if int64(len(body)) > maxBytes {
		return nil, errors.New("object exceeds maxBytes")
	}
	return append([]byte(nil), body...), nil
}

func (m *memObjects) PresignSponsorUpload(_ context.Context, key, contentType string, _ int64) (service.PresignedPost, error) {
	return service.PresignedPost{URL: "https://bucket.example/", AssetKey: key, Fields: map[string]string{"key": key, "Content-Type": contentType}}, nil
}

func (m *memObjects) DeleteSponsorAsset(_ context.Context, key string) error {
	delete(m.puts, m.bucket+"/"+key)
	return nil
}

func (m *memObjects) PresignStatsbookDownload(_ context.Context, key string) (string, error) {
	return "https://private.example/" + key + "?sig", nil
}

func (m *memObjects) DeleteStatsbookExport(ctx context.Context, key string) error {
	return m.DeleteSponsorAsset(ctx, key)
}

func (m *memObjects) PutStatsbookTemplate(_ context.Context, key string, body []byte) error {
	return m.PutObject(context.Background(), m.bucket, key, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", body)
}

func (m *memObjects) DeleteStatsbookTemplate(ctx context.Context, key string) error {
	return m.DeleteStatsbookExport(ctx, key)
}

// Story: a one-period bout with a star pass and a fouled-out blocker is finalized; the worker fills the StatsBook's
// IGRF (venue, teams, rosters, claimed officials), Score (jam, jammer, lead, trips, SP row), Lineups, and Penalties
// (codes, jam numbers, FO; skaters in WFTDA character order), stores it under statsbooks/{bout_id}/, and the owner's export flips to ready.
func TestStatsbookWorkerFillsTheWFTDAWorkbook(t *testing.T) {
	clock := newTestClock()
	q := &fakeQueue{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Objects, c.Statsbooks = clock.Now, &fakeObjects{}, q
		c.StatsbookTemplateFallback = true
	})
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
	must(t, w.Export(context.Background(), q.jobs[0]))
	stored := keys(objs.puts)
	if len(stored) != 1 || !strings.HasPrefix(stored[0], "books/statsbooks/"+bout.ID+"/") ||
		!strings.HasSuffix(stored[0], "/STATS-2026-12-05_HomeRollers_vs_AwayJammers.xlsx") {
		t.Fatalf("stored keys %v", keys(objs.puts))
	}
	xlsx := objs.puts[stored[0]]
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
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: final.ID, Status: store.ExportQueued})
	}))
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
	if b.count(t, `SELECT COUNT(*) FROM statsbook_exports WHERE bout_id = $1 AND status = 'failed'`, final.ID) != 1 {
		t.Fatal("a missing template must mark the export failed")
	}

	var tooMany service.BoutView
	o.into(o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID,
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 2_000_000}}), &tooMany)
	sbo2 := o.claim(t, tooMany, "sbo", "laptop2", "Alex")
	for range 39 {
		b.command(t, sbo2, tooMany.ID, service.Command{Type: "start_jam"})
		clock.advance(time.Second)
		b.command(t, sbo2, tooMany.ID, service.Command{Type: "end_jam"})
		clock.advance(30 * time.Second)
	}
	clock.advance(800 * time.Second)
	b.command(t, sbo2, tooMany.ID, service.Command{Type: "end_period"})
	if r := o.post("/api/bouts/"+tooMany.ID+"/finalize", map[string]string{}); r.status != 200 {
		t.Fatalf("finalize tooMany: %d %s", r.status, r.raw)
	}
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: tooMany.ID, Status: store.ExportQueued})
	}))
	w.Template = blankTemplate(t)
	permEvent := `{"Records":[{"messageId":"m4","body":"{\"bout_id\":\"` + tooMany.ID + `\"}"}]}`
	out, err = w.HandleSQS(context.Background(), json.RawMessage(permEvent))
	must(t, err)
	raw, _ = json.Marshal(out)
	if string(raw) != `{"batchItemFailures":[]}` {
		t.Fatalf("permanent row-overflow export error must not retry: %s", raw)
	}
	if b.count(t, `SELECT COUNT(*) FROM statsbook_exports WHERE bout_id = $1 AND status = 'failed'`, tooMany.ID) != 1 {
		t.Fatal("permanent row-overflow export error must mark the export failed")
	}
}

func makeStatsbookData(g *engine.Game, officials []service.StatsbookOfficial) service.StatsbookData {
	return service.StatsbookData{
		Bout: store.Bout{
			ID:        "b_test",
			Title:     "Regression Bout",
			EventDate: "2026-12-07",
			Status:    store.BoutFinal,
		},
		Rules: g.Rules(),
		Teams: service.BoutTeams{
			Home: service.TeamInfo{Name: "Home", Roster: []service.RosterSkater{{ID: "h1", Number: "1", Name: "H1"}, {ID: "h2", Number: "2", Name: "H2"}}},
			Away: service.TeamInfo{Name: "Away", Roster: []service.RosterSkater{{ID: "a1", Number: "1", Name: "A1"}, {ID: "a2", Number: "2", Name: "A2"}}},
		},
		Officials: officials,
		Game:      g,
	}
}

// Story: Overtime and Sudden Scoring jams preserve Trip 1 points in Trip 2 (not NI), >=10 trips without a Star Pass
// never overwrite the next jam's overflow cell, RolePLT/RoleJT map to IGRF + Lineups, and >38 jams returns an error.
func TestStatsbookExportOvertimeOverflowAndCombinedRoles(t *testing.T) {
	tpl := blankTemplate(t)
	verifyOvertimeStatsbookExport(t, tpl)
	verifySuddenScoringStarPassExport(t, tpl)
	verifyOverflowWithoutStarPassExport(t, tpl)
	verifyCombinedRolesAndRowLimitExport(t)
}

func verifyOvertimeStatsbookExport(t *testing.T, tpl []byte) {
	t.Helper()
	otGame := newGame(t, shortPeriodRules())
	otJam := startOvertimeJam(t, otGame)
	must(t, otGame.SetJamLineup(otJam, engine.Home, "h1", "", []string{"h2"}))
	must(t, otGame.SetJamLineup(otJam, engine.Away, "a1", "a2", []string{}))
	must(t, otGame.SetTripScore(otJam, engine.Home, 1, engine.TripScore{BeforeStarPass: 4}))
	must(t, otGame.SetTripScore(otJam, engine.Away, 1, engine.TripScore{BeforeStarPass: 3}))
	must(t, otGame.AdvanceTrip(otJam, engine.Away, 1))
	must(t, otGame.SetTripScore(otJam, engine.Away, 2, engine.TripScore{BeforeStarPass: 2}))
	must(t, otGame.AdvanceTrip(otJam, engine.Away, 2))
	must(t, otGame.RecordStarPass(otJam, engine.Away, 3))
	must(t, otGame.SetTripScore(otJam, engine.Away, 3, engine.TripScore{AfterStarPass: 1}))
	must(t, otGame.EndJam(250_000))

	otXlsx, err := statsbook.Export(tpl, makeStatsbookData(otGame, nil))
	must(t, err)
	otFile, err := excelize.OpenReader(bytes.NewReader(otXlsx))
	must(t, err)
	defer otFile.Close()

	// Period 2 Jam 1 is row 46; Overtime Jam 2 is row 47 (+ row 48 for Away SP).
	if ni, _ := otFile.GetCellValue("Score", "G47"); ni != "" {
		t.Fatalf("ImmediateScoring jam must leave NI blank, got %q", ni)
	}
	if got, _ := otFile.GetCellValue("Score", "H47"); got != "4" {
		t.Fatalf("Home OT Trip 1 points must land in Trip 2 (H47), got %q", got)
	}
	if total, err := otFile.CalcCellValue("Score", "Q47"); err != nil || total != "4" {
		t.Fatalf("Home OT Jam Total (Q47) = %q err=%v, want 4", total, err)
	}
	if fml, _ := otFile.GetCellFormula("Score", "AA47"); fml != "3+2" {
		t.Fatalf("Away OT Trip 1+2 formula (AA47) = %q, want 3+2", fml)
	}
	if total, err := otFile.CalcCellValue("Score", "AJ47"); err != nil || total != "5" {
		t.Fatalf("Away OT Jam Total (AJ47) = %q err=%v, want 5", total, err)
	}
	if spPts, _ := otFile.GetCellValue("Score", "AB48"); spPts != "1" {
		t.Fatalf("Away OT Trip 3 post-SP (AB48) = %q, want 1", spPts)
	}
}

func verifySuddenScoringStarPassExport(t *testing.T, tpl []byte) {
	t.Helper()
	ssRules := engine.StandardFlatTrackRules()
	ssRules.SuddenScoring = true
	ssRules.SuddenScoringMinPointsDifference = 0
	ssGame := newGame(t, ssRules)
	must(t, ssGame.StartJam(1_000))
	j1 := engine.JamID{Period: 1, Number: 1}
	must(t, ssGame.RecordStarPass(j1, engine.Home, 1))
	must(t, ssGame.SetTripScore(j1, engine.Home, 1, engine.TripScore{BeforeStarPass: 2, AfterStarPass: 2}))
	must(t, ssGame.AdvanceTrip(j1, engine.Home, 1))
	must(t, ssGame.SetTripScore(j1, engine.Home, 2, engine.TripScore{AfterStarPass: 1}))
	must(t, ssGame.EndJam(10_000))

	ssXlsx, err := statsbook.Export(tpl, makeStatsbookData(ssGame, nil))
	must(t, err)
	ssFile, err := excelize.OpenReader(bytes.NewReader(ssXlsx))
	must(t, err)
	defer ssFile.Close()

	if got, _ := ssFile.GetCellValue("Score", "H4"); got != "2" {
		t.Fatalf("SuddenScoring Trip 1 pre-SP (H4) = %q, want 2", got)
	}
	if fml, _ := ssFile.GetCellFormula("Score", "H5"); fml != "2+1" {
		t.Fatalf("SuddenScoring Trip 1+2 post-SP formula (H5) = %q, want 2+1", fml)
	}
	if tot, _ := ssFile.CalcCellValue("Score", "Q5"); tot != "3" {
		t.Fatalf("SuddenScoring SP Jam Total (Q5) = %q, want 3", tot)
	}
}

func verifyOverflowWithoutStarPassExport(t *testing.T, tpl []byte) {
	t.Helper()
	ovGame := newGame(t, engine.StandardFlatTrackRules())
	must(t, ovGame.StartJam(1_000))
	j1 := engine.JamID{Period: 1, Number: 1}
	for k := 1; k <= 10; k++ {
		must(t, ovGame.AdvanceTrip(j1, engine.Home, k))
	}
	must(t, ovGame.SetTripScore(j1, engine.Home, 10, engine.TripScore{BeforeStarPass: 2}))
	must(t, ovGame.SetTripScore(j1, engine.Home, 11, engine.TripScore{BeforeStarPass: 3}))
	must(t, ovGame.EndJam(10_000))
	must(t, ovGame.StartJam(40_000))
	j2 := engine.JamID{Period: 1, Number: 2}
	must(t, ovGame.AdvanceTrip(j2, engine.Home, 1))
	must(t, ovGame.SetTripScore(j2, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}))
	must(t, ovGame.EndJam(50_000))

	ovXlsx, err := statsbook.Export(tpl, makeStatsbookData(ovGame, nil))
	must(t, err)
	ovFile, err := excelize.OpenReader(bytes.NewReader(ovXlsx))
	must(t, err)
	defer ovFile.Close()

	if fml, _ := ovFile.GetCellFormula("Score", "P4"); fml != "2+3" {
		t.Fatalf("Jam 1 overflow formula (P4) = %q, want 2+3", fml)
	}
	if nextOverflow, _ := ovFile.GetCellValue("Score", "P5"); nextOverflow != "" {
		t.Fatalf("Jam 2 overflow cell (P5) was corrupted: %q", nextOverflow)
	}
	if nextFml, _ := ovFile.GetCellFormula("Score", "P5"); nextFml != "" {
		t.Fatalf("Jam 2 overflow formula (P5) was corrupted: %q", nextFml)
	}
	if got, _ := ovFile.GetCellValue("Score", "H5"); got != "1" {
		t.Fatalf("Jam 2 Trip 2 (H5) = %q, want 1", got)
	}
}

func verifyCombinedRolesAndRowLimitExport(t *testing.T) {
	t.Helper()
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.StartJam(1_000))
	must(t, g.EndJam(10_000))

	officials := []service.StatsbookOfficial{
		{Role: service.RolePLT, Name: "Pat"},
		{Role: service.RoleJT, Name: "Sam"},
		{Role: service.RolePLT1, Name: "Dee"},
		{Role: service.RolePLT2, Name: "Eli"},
	}
	roleXlsx, err := statsbook.Export(blankTemplate(t), makeStatsbookData(g, officials))
	must(t, err)
	roleFile, err := excelize.OpenReader(bytes.NewReader(roleXlsx))
	must(t, err)
	defer roleFile.Close()

	for ref, want := range map[string]string{
		"IGRF!A61":     "Penalty Lineup Tracker",
		"IGRF!C61":     "Pat",
		"IGRF!A62":     "Jam Timer",
		"IGRF!C62":     "Sam",
		"Lineups!P1":   "Dee / Pat",
		"Lineups!P43":  "Dee / Pat",
		"Lineups!AP1":  "Eli / Pat",
		"Lineups!AP43": "Eli / Pat",
	} {
		sh, cell, _ := strings.Cut(ref, "!")
		if got, _ := roleFile.GetCellValue(sh, cell); got != want {
			t.Errorf("%s = %q, want %q", ref, got, want)
		}
	}

	bigRules := engine.StandardFlatTrackRules()
	bigRules.PeriodDurationMs = 2_000_000
	bigGame := newGame(t, bigRules)
	playJams(t, bigGame, 39, 1_000)
	if _, err := statsbook.Export(blankTemplate(t), makeStatsbookData(bigGame, nil)); err == nil || !strings.Contains(err.Error(), "StatsBook needs") {
		t.Fatalf("expected >38 jam row error, got %v", err)
	}
}

// Story: Export recorded box trips, configured foul-outs, and expulsions into the February 2025 workbook.
// CRG StatsbookExporter.fillBoxHead only fills headers. These rows use the elapsed service behavior
// covered by CRG BoxTripImplTests.testStartStopTimer and WFTDA's log layout.
func TestStatsbookExportsPenaltyBoxCustomFoulOutAndExpulsions(t *testing.T) {
	tpl := blankTemplate(t)
	verifyPenaltyBoxAndExpulsionsExport(t, tpl)
	verifyZeroFoulOutLimitSuppressesFO(t, tpl)
}

func verifyPenaltyBoxAndExpulsionsExport(t *testing.T, tpl []byte) {
	t.Helper()
	rules := shortPeriodRules()
	rules.FoulOutLimit = 5
	g := newGame(t, rules)
	homeRoster := []engine.Skater{
		{ID: "h1", Number: "1", Name: "H1"},
		{ID: "h2", Number: "2", Name: "H2"},
		{ID: "h3", Number: "3", Name: "H3"},
	}
	awayRoster := []engine.Skater{
		{ID: "a1", Number: "1", Name: "A1"},
		{ID: "a2", Number: "2", Name: "A2"},
		{ID: "a3", Number: "3", Name: "A3"},
	}
	must(t, g.SetTeamRoster(engine.Home, homeRoster))
	must(t, g.SetTeamRoster(engine.Away, awayRoster))

	must(t, g.StartJam(1_000))
	j11 := engine.JamID{Period: 1, Number: 1}
	must(t, g.SetJamLineup(j11, engine.Home, "h1", "h2", []string{"h3"}))
	must(t, g.SetJamLineup(j11, engine.Away, "a1", "a2", []string{"a3"}))
	_, err := g.StartBoxTrip(2_000, engine.Home, "h1", 1)
	must(t, err)
	for _, code := range []string{"B", "C", "D", "E", "F"} {
		_, err = g.RecordPenalty(3_000, engine.Home, "h2", code, j11, false)
		must(t, err)
	}
	_, err = g.RecordPenalty(4_000, engine.Away, "a1", "G", j11, false)
	must(t, err)
	must(t, g.RemoveSkaterFromPlay(5_000, engine.Away, "a1", "expulsion"))
	must(t, g.EndJam(40_000))

	subTrip, err := g.StartBoxTrip(45_000, engine.Home, "h3", 1)
	must(t, err)
	must(t, g.SubstituteBoxTrip(46_000, subTrip, "h1"))
	must(t, g.StartJam(75_000))
	must(t, g.EndJam(140_000))

	must(t, g.StartJam(175_000))
	j21 := engine.JamID{Period: 2, Number: 1}
	must(t, g.SetJamLineup(j21, engine.Away, "a1", "a2", []string{"a3"}))
	_, err = g.StartBoxTrip(183_000, engine.Away, "a2", 1)
	must(t, err)
	must(t, g.RemoveSkaterFromPlay(190_000, engine.Away, "a2", "expulsion"))
	_, err = g.RecordPenalty(191_000, engine.Home, "h3", "EXP", j21, false)
	must(t, err)
	must(t, g.EndJam(195_000))

	d := makeStatsbookData(g, []service.StatsbookOfficial{{Role: service.RolePBT, Name: "Quinn"}})
	d.Teams.Home.ColorHex = "#112233"
	d.Teams.Away.ColorHex = "#ddeeff"
	d.Teams.Home.Roster = append(d.Teams.Home.Roster, service.RosterSkater{ID: "h3", Number: "3", Name: "H3"})
	d.Teams.Away.Roster = append(d.Teams.Away.Roster, service.RosterSkater{ID: "a3", Number: "3", Name: "A3"})

	xlsx, err := statsbook.Export(tpl, d)
	must(t, err)
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	must(t, err)
	defer f.Close()

	for ref, want := range map[string]string{
		"Penalty Box!L1": "Quinn", "Penalty Box!AC1": "Quinn", "Penalty Box!L44": "Quinn", "Penalty Box!AC44": "Quinn",
		"Penalty Box!A4": "1", "Penalty Box!B4": "1", "Penalty Box!C4": "", "Penalty Box!D4": "#112233",
		"Penalty Box!E4": "1", "Penalty Box!F4": "J", "Penalty Box!G4": "0:00", "Penalty Box!H4": "0:20", "Penalty Box!I4": "0:30", "Penalty Box!J4": "",
		"Penalty Box!A5": "1", "Penalty Box!B5": "2", "Penalty Box!C5": "X", "Penalty Box!E5": "3/1", "Penalty Box!F5": "B", "Penalty Box!I5": "0:30",
		"Penalty Box!R47": "2", "Penalty Box!S47": "1", "Penalty Box!T47": "", "Penalty Box!U47": "#ddeeff",
		"Penalty Box!V47": "2", "Penalty Box!W47": "P", "Penalty Box!X47": "0:00", "Penalty Box!Y47": "", "Penalty Box!Z47": "", "Penalty Box!AA47": "0:12",
		"Penalties!F6": "F", "Penalties!F7": "1", "Penalties!K6": "FO", "Penalties!K7": "1",
		"Penalties!Q4": "G", "Penalties!Z4": "G", "Penalties!Z5": "1",
		"Penalties!BB6": "EXP", "Penalties!BB7": "1",
		"Penalties!AD8": "EXP", "Penalties!AM8": "EXP", "Penalties!AM9": "1",
	} {
		sheet, cell, _ := strings.Cut(ref, "!")
		if got, err := f.GetCellValue(sheet, cell); err != nil || got != want {
			t.Errorf("%s = %q (err=%v), want %q", ref, got, err, want)
		}
	}
}

func verifyZeroFoulOutLimitSuppressesFO(t *testing.T, tpl []byte) {
	t.Helper()
	rules := engine.StandardFlatTrackRules()
	rules.FoulOutLimit = 0
	g := newGame(t, rules)
	must(t, g.SetTeamRoster(engine.Home, []engine.Skater{{ID: "h1", Number: "1", Name: "H1"}}))
	must(t, g.StartJam(1_000))
	j1 := engine.JamID{Period: 1, Number: 1}
	for _, code := range []string{"B", "C", "D", "E", "F", "G", "H", "X"} {
		_, err := g.RecordPenalty(2_000, engine.Home, "h1", code, j1, false)
		must(t, err)
	}
	must(t, g.EndJam(10_000))

	xlsx, err := statsbook.Export(tpl, makeStatsbookData(g, nil))
	must(t, err)
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	must(t, err)
	defer f.Close()

	if got, _ := f.GetCellValue("Penalties", "I4"); got != "X" {
		t.Fatalf("8th penalty (I4) = %q, want X", got)
	}
	if fo, _ := f.GetCellValue("Penalties", "K4"); fo != "" {
		t.Fatalf("FoulOutLimit=0 must leave FO/EXP (K4) blank, got %q", fo)
	}
}

// Story: both the S3 presigned GET link and localserver's StatsBook route serve Content-Disposition with statsbook.Filename(...).
func TestStatsbookPresignedDownloadUsesWFTDAFilename(t *testing.T) {
	clock := newTestClock()
	q := &fakeQueue{}
	awsClient, _ := fakeAWS(t, "")
	s3Objs := wiring.NewS3Objects(awsClient, "site", "books")
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Objects, c.Statsbooks = clock.Now, s3Objs, q
		c.StatsbookTemplateFallback = true
	})
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{
		"home_team_id": o.home.ID, "away_team_id": o.away.ID, "event_date": "2026-12-14",
		"ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 60000},
	}), &bout)
	sbo := o.claim(t, bout, "sbo", "desk", "Alex")
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	if r := o.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}); r.status != http.StatusOK {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}

	data, err := b.svc.StatsbookData(context.Background(), bout.ID)
	must(t, err)
	wantName := statsbook.Filename(data)
	wantDisp := `attachment; filename="` + wantName + `"`

	worker := &statsbook.Worker{Service: b.svc, Objects: awsClient, Bucket: "books", Template: blankTemplate(t)}
	must(t, worker.Export(context.Background(), q.jobs[0]))

	var st service.StatsbookStatus
	o.into(o.get("/api/bouts/"+bout.ID+"/statsbook"), &st)
	parsed, err := url.Parse(st.URL)
	must(t, err)
	if got := parsed.Query().Get("response-content-disposition"); got != wantDisp {
		t.Fatalf("presigned response-content-disposition = %q, want %q", got, wantDisp)
	}

	localObjs := localserver.NewLocalObjects(t.TempDir(), nil)
	localKey := "statsbooks/" + bout.ID + "/tok/" + wantName
	must(t, localObjs.PutObject(context.Background(), "", localKey, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", []byte("xlsx")))
	localURL, err := localObjs.PresignStatsbookDownload(context.Background(), localKey)
	must(t, err)
	mux := http.NewServeMux()
	localObjs.RegisterRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, localURL, nil))
	disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	must(t, err)
	if rec.Code != http.StatusOK || disposition != "attachment" || params["filename"] != wantName {
		t.Fatalf("localserver download status=%d Content-Disposition=%q, want attachment named %q", rec.Code, rec.Header().Get("Content-Disposition"), wantName)
	}
}
