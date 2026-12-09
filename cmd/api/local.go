package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"jamline/internal/localserver"
	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/wiring"
)

// serveLocal is development mode against a database migrated by mise run db:migrate: sponsor uploads and StatsBooks
// land in a local directory instead of S3, and the SPA is served from web/dist with CloudFront's extensionless rewrite.
func serveLocal(ctx context.Context, env *wiring.Env) error {
	listen := envOr("JAMLINE_LISTEN", "127.0.0.1:8080")
	// Root-relative URLs keep uploads and downloads same-origin whether the browser says localhost or 127.0.0.1.
	var svc *service.Service
	objects := localserver.NewLocalObjects(envOr("JAMLINE_LOCAL_OBJECTS", "bin/local-objects"), func(cookie string) (service.Session, error) {
		return svc.VerifySession(cookie)
	})
	if env.Config.Objects == nil {
		env.Config.Objects = objects
	}
	queue := localserver.NewLocalQueue()
	defer queue.Wait()
	if env.Config.Statsbooks == nil {
		env.Config.Statsbooks = queue
	}
	template, err := statsbook.LoadTemplate()
	if err != nil && !errors.Is(err, statsbook.ErrNoTemplate) {
		slog.Warn("configured local StatsBook template rejected", "error", err)
	}
	env.Config.StatsbookTemplateFallback = len(template) > 0
	svc, err = service.New(env.Config)
	if err != nil {
		return err
	}
	queue.Worker = &statsbook.Worker{Service: svc, Objects: objects, Template: template}
	mux := http.NewServeMux()
	mux.Handle("/api/", service.NewHandler(svc, env.Handler))
	objects.RegisterRoutes(mux)
	mux.Handle("/", localserver.SPAHandler(os.DirFS(envOr("JAMLINE_WEB_DIR", "web/dist"))))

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
