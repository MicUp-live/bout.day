package statsbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"jamline/internal/service"
	"jamline/internal/store"
)

const xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

var errPermanentExport = errors.New("permanent statsbook export failure")

type ObjectWriter interface {
	PutObject(ctx context.Context, bucket, key, contentType string, body []byte) error
}

// Worker turns one finalized bout into a stored .xlsx and records where it is.
type Worker struct {
	Service  *service.Service
	Objects  ObjectWriter
	Bucket   string
	Template []byte
}

// Export is idempotent: a redelivered message rewrites the same key and marks the same row ready.
func (w *Worker) Export(ctx context.Context, boutID string) error {
	data, err := w.Service.StatsbookData(ctx, boutID)
	if err != nil {
		return err
	}
	if data.Bout.Status != store.BoutFinal {
		return service.ErrBoutNotFinal
	}
	if len(w.Template) == 0 {
		_ = w.Service.MarkStatsbook(ctx, boutID, store.ExportFailed, "")
		return ErrNoTemplate
	}
	xlsx, err := Export(w.Template, data)
	if err != nil {
		_ = w.Service.MarkStatsbook(ctx, boutID, store.ExportFailed, "")
		return fmt.Errorf("%w: %w", errPermanentExport, err)
	}
	key := "statsbooks/" + boutID + "/" + Filename(data)
	if err := w.Objects.PutObject(ctx, w.Bucket, key, xlsxType, xlsx); err != nil {
		return err
	}
	return w.Service.MarkStatsbook(ctx, boutID, store.ExportReady, key)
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
		var msg struct {
			BoutID string `json:"bout_id"`
		}
		if err := json.Unmarshal([]byte(r.Body), &msg); err != nil || msg.BoutID == "" {
			slog.ErrorContext(ctx, "dropping malformed statsbook message", "message_id", r.MessageID)
			continue
		}
		err := w.Export(ctx, msg.BoutID)
		switch {
		case err == nil:
		case errors.Is(err, ErrNoTemplate), errors.Is(err, errPermanentExport), errors.Is(err, service.ErrBoutNotFound), errors.Is(err, service.ErrBoutNotFinal):
			slog.ErrorContext(ctx, "statsbook export cannot succeed", "bout_id", msg.BoutID, "error", err)
		default:
			slog.WarnContext(ctx, "statsbook export will retry", "bout_id", msg.BoutID, "error", err)
			resp.BatchItemFailures = append(resp.BatchItemFailures, batchItemFailure{ItemIdentifier: r.MessageID})
		}
	}
	return resp, nil
}
