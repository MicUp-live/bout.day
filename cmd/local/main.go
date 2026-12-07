// Command local runs a self-contained offline JamLine server with embedded SQLite, SSE real-time updates, and the
// embedded web SPA — requiring zero cloud resources or external databases.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"jamline/internal/localserver"
	"jamline/web"
)

var version = "dev"

func main() {
	var (
		listen            = flag.String("listen", envOr("JAMLINE_LISTEN", ":8080"), "HTTP listen address (use :8080 for venue LAN or 127.0.0.1:8080 for localhost only)")
		dataDir           = flag.String("data-dir", envOr("JAMLINE_DATA_DIR", defaultDataDir()), "directory for SQLite database, signing key, and local uploads")
		webDir            = flag.String("web-dir", os.Getenv("JAMLINE_WEB_DIR"), "optional directory overriding the embedded web UI")
		statsbookTemplate = flag.String("statsbook-template", os.Getenv("STATSBOOK_TEMPLATE"), "optional path to blank WFTDA StatsBook .xlsx template")
		secureCookies     = flag.Bool("secure-cookies", false, "require HTTPS for session cookies (enable behind a TLS reverse proxy)")
		showVersion       = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("jamline %s\n", version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := localserver.New(ctx, localserver.Config{
		DataDir:           *dataDir,
		WebFS:             web.Dist(),
		WebDir:            *webDir,
		StatsbookTemplate: *statsbookTemplate,
		SecureCookies:     *secureCookies,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "jamline:", err)
		os.Exit(1)
	}
	defer func() { _ = srv.Close() }()

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "jamline:", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()

	printStartupBanner(ln.Addr(), *dataDir)

	if err := httpServer.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

func printStartupBanner(addr net.Addr, dataDir string) {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		slog.Info("jamline offline server listening", "addr", addr.String(), "data_dir", dataDir)
		return
	}
	port := tcpAddr.Port
	fmt.Printf("JamLine %s (offline local mode — no cloud resources)\n", version)
	fmt.Printf("  Data:  %s\n", dataDir)
	if tcpAddr.IP == nil || tcpAddr.IP.IsUnspecified() {
		fmt.Printf("  Local: http://localhost:%d\n", port)
		for _, ip := range lanIPv4s() {
			fmt.Printf("  LAN:   http://%s:%d\n", ip, port)
		}
	} else {
		fmt.Printf("  URL:   http://%s\n", tcpAddr.String())
	}
}

func lanIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			ips = append(ips, v4.String())
		}
	}
	return ips
}

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "jamline")
	}
	return "jamline-data"
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
