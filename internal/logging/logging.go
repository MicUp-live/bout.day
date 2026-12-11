// Package logging configures the process-wide slog logger: JSON lines in Lambda so CloudWatch Logs Insights can
// filter on fields, text locally, LOG_LEVEL/LOG_FORMAT overrides, and request_id on every record logged with an
// invocation context.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

type requestIDKey struct{}

// WithRequestID tags ctx with the Lambda request ID so every *Context log call made while serving it carries it.
func WithRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the request ID ctx was tagged with, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// ParseLevel maps LOG_LEVEL values (debug, info, warn, error) to a level; anything else is info.
func ParseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// New builds a logger writing format ("json" or "text") at level to w, adding request_id from the record's context.
func New(w io.Writer, format string, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler = slog.NewTextHandler(w, opts)
	if strings.EqualFold(strings.TrimSpace(format), "json") {
		h = slog.NewJSONHandler(w, opts)
	}
	return slog.New(requestIDHandler{h})
}

// Setup installs the default logger: JSON inside Lambda, text elsewhere, unless LOG_FORMAT says otherwise.
func Setup() {
	format := os.Getenv("LOG_FORMAT")
	if format == "" {
		format = "text"
		if os.Getenv("AWS_LAMBDA_RUNTIME_API") != "" {
			format = "json"
		}
	}
	slog.SetDefault(New(os.Stderr, format, ParseLevel(os.Getenv("LOG_LEVEL"))))
}

type requestIDHandler struct{ slog.Handler }

func (h requestIDHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}
