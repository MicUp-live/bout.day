// Package lambdart is the Lambda custom runtime (provided.al2023) loop: fetch the next invocation, run the handler,
// post the result. It replaces aws-lambda-go so the functions add no dependency for it.
package lambdart

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"jamline/internal/logging"
)

type Handler func(ctx context.Context, event json.RawMessage) (any, error)

// Start serves invocations until the runtime API goes away; it only returns by exiting the process.
func Start(h Handler) {
	api := os.Getenv("AWS_LAMBDA_RUNTIME_API")
	if api == "" {
		fmt.Fprintln(os.Stderr, "AWS_LAMBDA_RUNTIME_API is not set; this binary runs inside AWS Lambda")
		os.Exit(1)
	}
	if err := Serve(context.Background(), "http://"+api, &http.Client{}, h); err != nil {
		fmt.Fprintln(os.Stderr, "lambda runtime:", err)
		os.Exit(1)
	}
}

// Serve is the invocation loop against base (http://host:port); it returns when the context ends or the API fails.
func Serve(ctx context.Context, base string, client *http.Client, h Handler) error {
	base += "/2018-06-01/runtime"
	for ctx.Err() == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/invocation/next", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		event, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("next invocation: status %d", resp.StatusCode)
		}
		id := resp.Header.Get("Lambda-Runtime-Aws-Request-Id")
		if trace := resp.Header.Get("Lambda-Runtime-Trace-Id"); trace != "" {
			_ = os.Setenv("_X_AMZN_TRACE_ID", trace)
		}
		invCtx := logging.WithRequestID(ctx, id)
		out, herr := invokeWithDeadline(invCtx, h, resp.Header.Get("Lambda-Runtime-Deadline-Ms"), event)
		path, body := base+"/invocation/"+id+"/response", out
		if herr != nil {
			slog.ErrorContext(invCtx, "invocation failed", "error", herr)
			path = base + "/invocation/" + id + "/error"
			body, _ = json.Marshal(map[string]string{"errorMessage": herr.Error(), "errorType": "HandlerError"})
		}
		if err := postInvocationResult(ctx, client, path, body); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func postInvocationResult(ctx context.Context, client *http.Client, path string, body []byte) error {
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	post.Header.Set("Content-Type", "application/json")
	r, err := client.Do(post)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		return fmt.Errorf("post %s: status %d: %s", path, r.StatusCode, bytes.TrimSpace(snippet))
	}
	_, _ = io.Copy(io.Discard, r.Body)
	return nil
}

func invokeWithDeadline(ctx context.Context, h Handler, deadlineHeader string, event []byte) ([]byte, error) {
	if ms, err := strconv.ParseInt(deadlineHeader, 10, 64); err == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, time.UnixMilli(ms))
		defer cancel()
	}
	return invoke(ctx, h, event)
}

func invoke(ctx context.Context, h Handler, event json.RawMessage) (out []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	v, err := h(ctx, event)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}
