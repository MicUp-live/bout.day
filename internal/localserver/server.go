// Package localserver wires a zero-cloud JamLine HTTP server backed by embedded SQLite, local disk objects,
// in-process StatsBook export, and an in-process SSE hub.
package localserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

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
	queue   *LocalQueue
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

	var svc *service.Service
	objects := NewLocalObjects(filepath.Join(cfg.DataDir, "objects"), func(cookie string) (service.Session, error) {
		return svc.VerifySession(cookie)
	})
	queue := NewLocalQueue()
	hub := pubsub.NewSSEHub()
	template, err := loadTemplate(cfg.StatsbookTemplate)
	if err != nil && !errors.Is(err, statsbook.ErrNoTemplate) {
		slog.Warn("configured local StatsBook template rejected", "error", err)
	}

	svc, err = service.New(service.Config{
		Repo:                      repo,
		Broadcaster:               hub,
		TokenKey:                  tokenKey,
		Objects:                   objects,
		Statsbooks:                queue,
		StatsbookTemplateFallback: len(template) > 0,
		Realtime: func(context.Context) (*service.RealtimeInfo, error) {
			return &service.RealtimeInfo{SSEURL: "/_local/events"}, nil
		},
	})
	if err != nil {
		_ = repo.Close()
		return nil, err
	}

	queue.Worker = &statsbook.Worker{Service: svc, Objects: objects, Template: template}

	webFS, err := resolveWebFS(cfg.WebDir, cfg.WebFS)
	if err != nil {
		_ = repo.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", service.NewHandler(svc, service.HandlerConfig{InsecureCookies: !cfg.SecureCookies, ValidateStatsbookTemplate: statsbook.ValidateTemplate}))
	mux.Handle("GET /_local/events", hub)
	objects.RegisterRoutes(mux)
	mux.Handle("/", SPAHandler(webFS))

	return &Server{Repo: repo, Service: svc, Hub: hub, queue: queue, handler: mux}, nil
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) Close() error {
	if s.queue != nil {
		s.queue.Wait()
	}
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
		return statsbook.ReadTemplate(override)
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

// readShell returns the crawlable homepage for "/" and the noindex app shell for every other route, as CloudFront does;
// bundles built before app.html existed fall back to index.html.
func readShell(root fs.FS, home bool) ([]byte, error) {
	if !home {
		if shell, err := fs.ReadFile(root, "app.html"); err == nil {
			return shell, nil
		}
	}
	return fs.ReadFile(root, "index.html")
}

// SPAHandler serves static files and falls back to index.html for extensionless SPA routes, mirroring CloudFront routing.
func SPAHandler(root fs.FS) http.Handler {
	if root == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "web UI bundle not embedded; build with mise run build:local or pass -web-dir", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/docs/walkthrough" || p == "/docs/walkthrough/":
			redirectToHelp(w, r)
		case strings.HasPrefix(p, "/docs/"):
			serveDocs(w, r, root, files)
		case path.Ext(p) == "":
			serveShell(w, root, p == "/")
		default:
			files.ServeHTTP(w, r)
		}
	})
}

func redirectToHelp(w http.ResponseWriter, r *http.Request) {
	target := "/docs/help/"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
}

func serveDocs(w http.ResponseWriter, r *http.Request, root fs.FS, files http.Handler) {
	if strings.HasSuffix(r.URL.Path, "/") {
		if _, err := fs.Stat(root, strings.TrimPrefix(r.URL.Path, "/")+"index.html"); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	files.ServeHTTP(w, r)
}

func serveShell(w http.ResponseWriter, root fs.FS, home bool) {
	shell, err := readShell(root, home)
	if err != nil {
		http.Error(w, "index.html missing from web bundle", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if !home {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	_, _ = w.Write(shell)
}

// LocalQueue runs StatsBook exports in-process instead of through SQS and tracks in-flight jobs for clean shutdown.
type LocalQueue struct {
	Worker *statsbook.Worker
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func NewLocalQueue() *LocalQueue {
	return &LocalQueue{}
}

func (q *LocalQueue) EnqueueStatsbook(_ context.Context, job service.StatsbookJob) error {
	q.mu.Lock()
	if q.closed || q.Worker == nil {
		q.mu.Unlock()
		return service.ErrUnavailable
	}
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		if err := q.Worker.Export(context.Background(), job); err != nil {
			slog.Error("local StatsBook export failed", "bout_id", job.BoutID, "error", err)
		}
	}()
	return nil
}

func (q *LocalQueue) Wait() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.wg.Wait()
}

const sponsorObjectPrefix = "sponsors/"

var sponsorAssetRe = regexp.MustCompile(`^[a-f0-9]{8,64}\.(webp|png|jpg)$`)

// LocalObjects stores sponsor assets and StatsBook exports on disk for offline and local dev servers.
type LocalObjects struct {
	dir           string
	verifySession func(string) (service.Session, error)
}

func NewLocalObjects(dir string, verifySession func(string) (service.Session, error)) *LocalObjects {
	return &LocalObjects{dir: dir, verifySession: verifySession}
}

func (o *LocalObjects) RegisterRoutes(mux *http.ServeMux) {
	files := noDirFS{http.Dir(o.dir)}
	mux.Handle("POST /_local/objects", o)
	mux.Handle("GET /sponsors/", http.StripPrefix("/", http.FileServer(files)))
	statsbooks := http.StripPrefix("/_local/", http.FileServer(files))
	mux.Handle("GET /_local/statsbooks/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.verifySession != nil {
			c, err := r.Cookie(service.SessionCookie)
			if err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if _, err := o.verifySession(c.Value); err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		if strings.HasSuffix(r.URL.Path, ".xlsx") {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(r.URL.Path)}))
		}
		statsbooks.ServeHTTP(w, r)
	}))
}

type noDirFS struct{ fs http.FileSystem }

func (n noDirFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil || stat.IsDir() {
		_ = f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}

func (o *LocalObjects) PresignSponsorUpload(_ context.Context, key, contentType string, _ int64) (service.PresignedPost, error) {
	return service.PresignedPost{URL: "/_local/objects", AssetKey: key, Fields: map[string]string{"key": key, "Content-Type": contentType}}, nil
}

func (o *LocalObjects) PresignStatsbookDownload(_ context.Context, key string) (string, error) {
	return "/_local/" + key, nil
}

func (o *LocalObjects) PutObject(_ context.Context, _, key, _ string, body []byte) error {
	return o.put(key, body)
}

func (o *LocalObjects) GetObject(_ context.Context, _, key string, maxBytes int64) ([]byte, error) {
	if !validObjectKey(key) {
		return nil, fmt.Errorf("refusing object key %q", key)
	}
	root, err := os.OpenRoot(o.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(key))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("object %q exceeds %d bytes", key, maxBytes)
	}
	return body, nil
}

func (o *LocalObjects) PutStatsbookTemplate(_ context.Context, key string, body []byte) error {
	return o.put(key, body)
}

func (o *LocalObjects) DeleteStatsbookTemplate(_ context.Context, key string) error {
	return o.delete(key)
}

func (o *LocalObjects) DeleteSponsorAsset(_ context.Context, key string) error {
	return o.delete(key)
}

func (o *LocalObjects) DeleteStatsbookExport(_ context.Context, key string) error {
	return o.delete(key)
}

func (o *LocalObjects) delete(key string) error {
	if !validObjectKey(key) {
		return fmt.Errorf("refusing object key %q", key)
	}
	root, err := os.OpenRoot(o.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.FromSlash(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func validObjectKey(key string) bool {
	if key == "" || strings.Contains(key, "\\") {
		return false
	}
	clean := path.Clean("/" + key)[1:]
	if clean != key || !filepath.IsLocal(filepath.FromSlash(key)) {
		return false
	}
	if strings.HasPrefix(key, sponsorObjectPrefix) {
		parts := strings.Split(key, "/")
		return len(parts) == 3 && parts[1] != "" && sponsorAssetRe.MatchString(parts[2])
	}
	if strings.HasPrefix(key, "templates/") {
		parts := strings.Split(key, "/")
		return len(parts) == 3 && parts[1] != "" && parts[2] == "statsbook.xlsx"
	}
	return strings.HasPrefix(key, "statsbooks/") && strings.HasSuffix(key, ".xlsx")
}

func (o *LocalObjects) put(key string, body []byte) error {
	if !validObjectKey(key) {
		return fmt.Errorf("refusing object key %q", key)
	}
	if err := os.MkdirAll(o.dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(o.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	rel := filepath.FromSlash(key)
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return root.WriteFile(rel, body, 0o644)
}

// ServeHTTP accepts the same multipart form a browser posts to S3 after verifying an owner session cookie.
func (o *LocalObjects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var ownerID string
	if o.verifySession != nil {
		c, err := r.Cookie(service.SessionCookie)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		sess, err := o.verifySession(c.Value)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ownerID = sess.UserID
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer file.Close()
	key := r.FormValue("key")
	if !validObjectKey(key) {
		http.Error(w, fmt.Sprintf("refusing object key %q", key), http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(key, sponsorObjectPrefix) || (ownerID != "" && !strings.HasPrefix(key, sponsorObjectPrefix+ownerID+"/")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(file)
	if err == nil {
		err = o.put(key, body)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
