package statsbook

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"jamline/internal/service"
	"jamline/internal/store"
)

const xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

var errPermanentExport = errors.New("permanent statsbook export failure")

type ObjectStore interface {
	PutObject(ctx context.Context, bucket, key, contentType string, body []byte) error
	GetObject(ctx context.Context, bucket, key string, maxBytes int64) ([]byte, error)
}

// Worker turns one finalized bout into a stored .xlsx and records where it is.
type Worker struct {
	Service  *service.Service
	Objects  ObjectStore
	Bucket   string
	Template []byte
}

// Export is idempotent: a redelivered message rewrites the same key and marks the same row ready.
func (w *Worker) Export(ctx context.Context, job service.StatsbookJob) error {
	data, err := w.Service.StatsbookData(ctx, job.BoutID)
	if err != nil {
		return err
	}
	if data.Bout.Status != store.BoutFinal {
		return service.ErrBoutNotFinal
	}
	userID := job.UserID
	if userID == "" {
		userID = data.Bout.OwnerID
	}
	var template []byte
	tplKey, err := w.Service.StatsbookTemplateKey(ctx, userID)
	switch {
	case err == nil:
		template, err = w.Objects.GetObject(ctx, w.Bucket, tplKey, maxTemplateBytes)
		if errors.Is(err, os.ErrNotExist) {
			template, err = w.Template, nil
		}
	case errors.Is(err, store.ErrNotFound):
		template, err = w.Template, nil
	}
	if err != nil {
		return err
	}
	if len(template) == 0 {
		return w.failExport(ctx, job, ErrNoTemplate)
	}
	xlsx, err := Export(template, data)
	if err != nil {
		return w.failExport(ctx, job, fmt.Errorf("%w: %w", errPermanentExport, err))
	}
	// A duplicate may finish after a template replacement. Only the winning object becomes downloadable.
	key := "statsbooks/" + job.BoutID + "/" + rand.Text() + "/" + Filename(data)
	if err := w.Objects.PutObject(ctx, w.Bucket, key, xlsxType, xlsx); err != nil {
		return err
	}
	if err := w.Service.FinishStatsbook(ctx, job, store.ExportReady, key); err != nil {
		return err
	}
	w.pruneIdempotencyKeys(ctx)
	return nil
}

const (
	pruneBatch      = 500
	pruneMaxBatches = 5
)

// pruneIdempotencyKeys rides on finished exports because nothing else sweeps expired command keys; it is bounded so
// the export Lambda stays short, and a failure never fails an export that already succeeded.
func (w *Worker) pruneIdempotencyKeys(ctx context.Context) {
	for range pruneMaxBatches {
		n, err := w.Service.PruneIdempotencyKeys(ctx, pruneBatch)
		if err != nil {
			slog.WarnContext(ctx, "idempotency key prune failed after statsbook export", "error", err)
			return
		}
		if n < pruneBatch {
			return
		}
	}
}

func (w *Worker) failExport(ctx context.Context, job service.StatsbookJob, cause error) error {
	if err := w.Service.FinishStatsbook(ctx, job, store.ExportFailed, ""); err != nil {
		return err
	}
	return cause
}

type sqsEvent struct {
	Records []struct {
		MessageID string `json:"messageId"`
		Body      string `json:"body"`
	} `json:"Records"`
}

type batchItemFailure struct {
	ItemIdentifier string `json:"itemIdentifier"`
}

type SQSBatchResponse struct {
	BatchItemFailures []batchItemFailure `json:"batchItemFailures"`
}

// HandleSQS reports only transient failures back for redelivery (and the DLQ after three receives); a missing template
// or a malformed message would fail identically every time, so those are dropped after being marked failed.
func (w *Worker) HandleSQS(ctx context.Context, raw json.RawMessage) (any, error) {
	var ev sqsEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, err
	}
	resp := SQSBatchResponse{BatchItemFailures: []batchItemFailure{}}
	for _, r := range ev.Records {
		var msg service.StatsbookJob
		if err := json.Unmarshal([]byte(r.Body), &msg); err != nil || msg.BoutID == "" {
			slog.ErrorContext(ctx, "dropping malformed statsbook message", "message_id", r.MessageID)
			continue
		}
		err := w.Export(ctx, msg)
		switch {
		case err == nil:
		case errors.Is(err, ErrNoTemplate), errors.Is(err, errPermanentExport), errors.Is(err, service.ErrBoutNotFound), errors.Is(err, service.ErrBoutNotFinal):
			slog.ErrorContext(ctx, "statsbook export cannot succeed", "bout_id", msg.BoutID, "export_request_id", msg.RequestID, "error", err)
		default:
			slog.WarnContext(ctx, "statsbook export will retry", "bout_id", msg.BoutID, "export_request_id", msg.RequestID, "error", err)
			resp.BatchItemFailures = append(resp.BatchItemFailures, batchItemFailure{ItemIdentifier: r.MessageID})
		}
	}
	return resp, nil
}
