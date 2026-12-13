package contracts

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/store"
)

type statsbookSubmitFunc func(context.Context, service.StatsbookJob) error

func (f statsbookSubmitFunc) EnqueueStatsbook(ctx context.Context, job service.StatsbookJob) error {
	return f(ctx, job)
}

var errQueueOffline = errors.New("queue unavailable")

// Story: when queue submission fails, a finalized bout stays final and its StatsBook can be retried and downloaded.
func TestStatsbookSubmissionFailureCanBeRetried(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int32
	}{
		{"after finalization", 1},
		{"on manual export", 2},
	} {
		t.Run(tc.name, func(t *testing.T) { verifyStatsbookSubmissionRetry(t, tc.failAt) })
	}
}

func verifyStatsbookSubmissionRetry(t *testing.T, failAt int32) {
	t.Helper()
	var attempts atomic.Int32
	jobs := make(chan service.StatsbookJob, 3)
	queue := statsbookSubmitFunc(func(_ context.Context, job service.StatsbookJob) error {
		attempt := attempts.Add(1)
		jobs <- job
		if attempt == failAt {
			return errQueueOffline
		}
		return nil
	})
	b, o, bout, objects := newStatsbookSubmissionBout(t, queue)
	path := "/api/bouts/" + bout.ID
	if r := o.post(path+"/finalize", map[string]string{}); r.status != http.StatusOK {
		t.Fatalf("finalization must succeed independently of the queue: %d %s", r.status, r.raw)
	}
	first := submittedStatsbookJob(t, jobs)
	if failAt == 2 {
		if r := o.post(path+"/statsbook", map[string]string{}); r.status != http.StatusServiceUnavailable || r.code() != "STATSBOOK_SUBMISSION_FAILED" {
			t.Fatalf("manual submission failure must be retryable: %d %s", r.status, r.raw)
		}
		first = submittedStatsbookJob(t, jobs)
	}
	failed := readStatsbookStatus(t, o, path)
	if failed.Status != store.ExportFailed || failed.URL != "" {
		t.Fatalf("submission failure must be visible without a download: %+v", failed)
	}
	var queued service.StatsbookStatus
	r := o.post(path+"/statsbook", map[string]string{})
	o.into(r, &queued)
	if r.status != http.StatusAccepted || queued.Status != store.ExportQueued {
		t.Fatalf("retry must queue a new export: %d %s", r.status, r.raw)
	}
	retry := submittedStatsbookJob(t, jobs)
	if first.RequestID == "" || retry.RequestID == "" || first.RequestID == retry.RequestID {
		t.Fatalf("each submission needs its own request ID: %q and %q", first.RequestID, retry.RequestID)
	}
	worker := &statsbook.Worker{Service: b.svc, Objects: objects, Bucket: objects.bucket, Template: blankTemplate(t)}
	must(t, worker.Export(context.Background(), retry))
	assertReadyStatsbookDownload(t, o, path, objects)
}

// Story: a submitter and worker from an older export can finish after the Head NSO's retry without replacing its download.
func TestStatsbookLateSubmissionFailureAndWorkerCannotReplaceRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobs := make(chan service.StatsbookJob, 2)
	release := make(chan struct{})
	var attempts atomic.Int32
	queue := statsbookSubmitFunc(func(_ context.Context, job service.StatsbookJob) error {
		attempt := attempts.Add(1)
		jobs <- job
		if attempt != 1 {
			return nil
		}
		select {
		case <-release:
			return errQueueOffline
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	b, o, bout, objects := newStatsbookSubmissionBout(t, queue)
	path := "/api/bouts/" + bout.ID
	sess := o.session(t)
	done := make(chan error, 1)
	go func() {
		_, err := b.svc.FinalizeBout(ctx, sess, bout.ID)
		done <- err
	}()
	var older service.StatsbookJob
	select {
	case older = <-jobs:
	case <-ctx.Done():
		t.Fatal("finalization did not reach the queue")
	}
	if status := readStatsbookStatus(t, o, path); status.Status != store.ExportQueued {
		t.Fatalf("the export must be committed before submission: %+v", status)
	}
	if r := o.post(path+"/statsbook", map[string]string{}); r.status != http.StatusAccepted {
		t.Fatalf("retry while first submission is pending: %d %s", r.status, r.raw)
	}
	worker := &statsbook.Worker{Service: b.svc, Objects: objects, Bucket: objects.bucket, Template: blankTemplate(t)}
	must(t, worker.Export(ctx, submittedStatsbookJob(t, jobs)))
	ready := assertReadyStatsbookDownload(t, o, path, objects)
	close(release)
	select {
	case err := <-done:
		must(t, err)
	case <-ctx.Done():
		t.Fatal("finalization did not return after the queue failed")
	}
	if got := readStatsbookStatus(t, o, path); got != ready {
		t.Fatalf("a stale submission failure changed the retry download: %+v", got)
	}
	must(t, worker.Export(ctx, older))
	if got := readStatsbookStatus(t, o, path); got != ready {
		t.Fatalf("a stale worker changed the retry download: %+v", got)
	}
}

// Story: losing a connection after the queued row commits still leaves a failed export the Head NSO can retry.
func TestStatsbookCancelledSubmissionRecordsFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempts atomic.Int32
	queue := statsbookSubmitFunc(func(ctx context.Context, _ service.StatsbookJob) error {
		if attempts.Add(1) == 2 {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	b, o, bout, _ := newStatsbookSubmissionBout(t, queue)
	path := "/api/bouts/" + bout.ID
	if r := o.post(path+"/finalize", map[string]string{}); r.status != http.StatusOK {
		t.Fatalf("finalize: %d %s", r.status, r.raw)
	}
	if _, err := b.svc.RequestStatsbook(ctx, o.session(t), bout.ID); !errors.Is(err, service.ErrStatsbookSubmission) {
		t.Fatalf("cancelled queue submission: %v", err)
	}
	if got := readStatsbookStatus(t, o, path); got.Status != store.ExportFailed {
		t.Fatalf("cancellation must not leave the export queued: %+v", got)
	}
}

func newStatsbookSubmissionBout(t *testing.T, queue statsbookSubmitFunc) (*backend, *owner, service.BoutView, *memObjects) {
	t.Helper()
	clock := newTestClock()
	objects := &memObjects{puts: map[string][]byte{}, bucket: "books"}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now, c.Statsbooks, c.Objects = clock.Now, queue, objects
		c.StatsbookTemplateFallback = true
	})
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{
		"home_team_id": o.home.ID, "away_team_id": o.away.ID, "title": "Retry Bout",
		"ruleset_overrides": map[string]any{"periods": 1, "period_duration_ms": 60_000},
	}), &bout)
	sbo := o.claim(t, bout, "sbo", "laptop", "Alex")
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(70 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	return b, o, bout, objects
}

func readStatsbookStatus(t *testing.T, o *owner, path string) service.StatsbookStatus {
	t.Helper()
	var status service.StatsbookStatus
	o.into(o.get(path+"/statsbook"), &status)
	return status
}

func submittedStatsbookJob(t *testing.T, jobs <-chan service.StatsbookJob) service.StatsbookJob {
	t.Helper()
	select {
	case job := <-jobs:
		return job
	default:
		t.Fatal("export request did not reach the queue")
		return service.StatsbookJob{}
	}
}

func assertReadyStatsbookDownload(t *testing.T, o *owner, path string, objects *memObjects) service.StatsbookStatus {
	t.Helper()
	status := readStatsbookStatus(t, o, path)
	key, ok := strings.CutPrefix(status.URL, "https://private.example/")
	if status.Status != store.ExportReady || !ok || !strings.HasSuffix(key, ".xlsx?sig") {
		t.Fatalf("expected a signed workbook download: %+v", status)
	}
	workbook := objects.puts[objects.bucket+"/"+strings.TrimSuffix(key, "?sig")]
	file, err := excelize.OpenReader(bytes.NewReader(workbook))
	must(t, err)
	defer file.Close()
	title, err := file.GetCellValue("IGRF", "B5")
	must(t, err)
	if title != "Retry Bout" {
		t.Fatalf("download belongs to the wrong bout: %q", title)
	}
	return status
}
