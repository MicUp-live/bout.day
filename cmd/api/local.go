package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/store/dsql"
	"jamline/internal/wiring"
)

// serveLocal is development mode: migrations run on start, sponsor uploads and StatsBooks land in a local directory
// instead of S3, and the SPA is served from web/dist with the same extensionless rewrite CloudFront applies.
func serveLocal(ctx context.Context, env *wiring.Env) error {
	if err := dsql.Migrate(ctx, env.Pool, env.Dialect); err != nil {
		return err
	}
	listen := envOr("JAMLINE_LISTEN", "127.0.0.1:8080")
	// Root-relative URLs keep uploads and downloads same-origin whether the browser says localhost or 127.0.0.1.
	objects := &localObjects{dir: envOr("JAMLINE_LOCAL_OBJECTS", "bin/local-objects")}
	if env.Config.Objects == nil {
		env.Config.Objects = objects
	}
	queue := &localQueue{}
	if env.Config.Statsbooks == nil {
		env.Config.Statsbooks = queue
	}
	svc, err := service.New(env.Config)
	if err != nil {
		return err
	}
	template, err := statsbook.LoadTemplate()
	if err != nil {
		slog.Warn("local StatsBook exports will be marked failed", "error", err)
	}
	queue.worker = &statsbook.Worker{Service: svc, Objects: objects, Template: template}
	mux := http.NewServeMux()
	mux.Handle("/api/", service.NewHandler(svc, env.Handler))
	mux.Handle("POST /_local/objects", objects)
	mux.Handle("GET /sponsors/", http.StripPrefix("/", http.FileServer(http.Dir(objects.dir))))
	mux.Handle("GET /_local/statsbooks/", http.StripPrefix("/_local/", http.FileServer(http.Dir(objects.dir))))
	mux.Handle("/", spa(envOr("JAMLINE_WEB_DIR", "web/dist")))

	srv := &http.Server{Addr: listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	slog.Info("jamline local api", "url", "http://"+listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// spa serves built assets and falls back to index.html for extensionless routes, like the CloudFront function.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Ext(r.URL.Path) == "" {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}

// localQueue runs the StatsBook export in-process instead of through SQS.
type localQueue struct{ worker *statsbook.Worker }

func (q *localQueue) EnqueueStatsbook(_ context.Context, boutID string) error {
	go func() {
		if err := q.worker.Export(context.Background(), boutID); err != nil {
			slog.Error("local StatsBook export failed", "bout_id", boutID, "error", err)
		}
	}()
	return nil
}

type localObjects struct {
	dir string
}

func (o *localObjects) PresignSponsorUpload(_ context.Context, key, contentType string, _ int64) (service.PresignedPost, error) {
	return service.PresignedPost{URL: "/_local/objects", AssetKey: key, Fields: map[string]string{"key": key, "Content-Type": contentType}}, nil
}

func (o *localObjects) PresignStatsbookDownload(_ context.Context, key string) (string, error) {
	return "/_local/" + key, nil
}

func (o *localObjects) PutObject(_ context.Context, _, key, _ string, body []byte) error {
	return o.put(key, body)
}

func (o *localObjects) put(key string, body []byte) error {
	clean := path.Clean("/" + key)[1:]
	if clean != key || !(strings.HasPrefix(key, "sponsors/") || strings.HasPrefix(key, "statsbooks/")) {
		return fmt.Errorf("refusing object key %q", key)
	}
	full := filepath.Join(o.dir, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, body, 0o644)
}

// ServeHTTP accepts the same multipart form a browser posts to S3.
func (o *localObjects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err == nil {
		err = o.put(r.FormValue("key"), body)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
