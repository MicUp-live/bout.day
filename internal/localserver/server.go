// Package localserver wires a zero-cloud JamLine HTTP server backed by embedded SQLite, local disk objects,
// in-process StatsBook export, and an in-process SSE hub.
package localserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"jamline/internal/pubsub"
	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/store/sqlite"
)

type Config struct {
	// DataDir holds jamline.db, token.key, and objects/ (sponsors and StatsBooks).
	DataDir string
	// WebFS is the embedded SPA filesystem (web.Dist()); WebDir overrides it when non-empty.
	WebFS fs.FS
	// WebDir optionally serves the SPA from disk instead of WebFS.
	WebDir string
	// StatsbookTemplate optionally overrides statsbook.LoadTemplate() lookup paths.
	StatsbookTemplate string
	// SecureCookies sets the Secure attribute on session cookies (enable when behind HTTPS).
	SecureCookies bool
}

type Server struct {
	Repo    *sqlite.Repository
	Service *service.Service
	Hub     *pubsub.SSEHub
	handler http.Handler
}

func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.DataDir == "" {
		return nil, fmt.Errorf("data directory is required")
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	tokenKey, err := loadOrCreateTokenKey(filepath.Join(cfg.DataDir, "token.key"))
	if err != nil {
		return nil, err
	}
	repo, err := sqlite.Open(ctx, filepath.Join(cfg.DataDir, "jamline.db"))
	if err != nil {
		return nil, err
	}

	objects := &localObjects{dir: filepath.Join(cfg.DataDir, "objects")}
	queue := &localQueue{}
	hub := pubsub.NewSSEHub()

	svc, err := service.New(service.Config{
		Repo:        repo,
		Broadcaster: hub,
		TokenKey:    tokenKey,
		Objects:     objects,
		Statsbooks:  queue,
		Realtime: func(context.Context) (*service.RealtimeInfo, error) {
			return &service.RealtimeInfo{SSEURL: "/_local/events"}, nil
		},
	})
	if err != nil {
		_ = repo.Close()
		return nil, err
	}

	template, err := loadTemplate(cfg.StatsbookTemplate)
	if err != nil {
		slog.Warn("StatsBook .xlsx export disabled until a blank WFTDA template is provided", "error", err)
	}
	queue.worker = &statsbook.Worker{Service: svc, Objects: objects, Template: template}

	webFS, err := resolveWebFS(cfg.WebDir, cfg.WebFS)
	if err != nil {
		_ = repo.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", service.NewHandler(svc, service.HandlerConfig{InsecureCookies: !cfg.SecureCookies}))
	mux.Handle("GET /_local/events", hub)
	mux.Handle("POST /_local/objects", objects)
	mux.Handle("GET /sponsors/", http.StripPrefix("/", http.FileServer(http.Dir(objects.dir))))
	mux.Handle("GET /_local/statsbooks/", http.StripPrefix("/_local/", http.FileServer(http.Dir(objects.dir))))
	mux.Handle("/", spaHandler(webFS))

	return &Server{Repo: repo, Service: svc, Hub: hub, handler: mux}, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) Close() error {
	if s.Repo != nil {
		return s.Repo.Close()
	}
	return nil
}

func loadOrCreateTokenKey(keyPath string) ([]byte, error) {
	if raw, err := os.ReadFile(keyPath); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		if len(trimmed) >= 32 {
			return []byte(trimmed), nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("generate token key: %w", err)
	}
	encoded := hex.EncodeToString(buf)
	if err := os.WriteFile(keyPath, []byte(encoded+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write token key: %w", err)
	}
	return []byte(encoded), nil
}

func loadTemplate(override string) ([]byte, error) {
	if override != "" {
		return os.ReadFile(override)
	}
	return statsbook.LoadTemplate()
}

func resolveWebFS(webDir string, embedded fs.FS) (fs.FS, error) {
	if webDir != "" {
		return os.DirFS(webDir), nil
	}
	if embedded != nil {
		return embedded, nil
	}
	if info, err := os.Stat("web/dist"); err == nil && info.IsDir() {
		return os.DirFS("web/dist"), nil
	}
	return nil, nil
}

func spaHandler(root fs.FS) http.Handler {
	if root == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "web UI bundle not embedded; build with mise run build:local or pass -web-dir", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Ext(r.URL.Path) == "" {
			index, err := fs.ReadFile(root, "index.html")
			if err != nil {
				http.Error(w, "index.html missing from web bundle", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(index)
			return
		}
		files.ServeHTTP(w, r)
	})
}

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
