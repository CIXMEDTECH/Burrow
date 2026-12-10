// Command burrow runs the Burrow mail server.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"burrow/internal/app"
	"burrow/internal/store"
	"burrow/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("burrow", app.Version)
		return
	}

	// Everything below has sensible defaults for the Docker image; the
	// flags exist for development and unusual setups only.
	dataDir := flag.String("data", env("BURROW_DATA", "/data"), "data directory")
	addrs := app.Addrs{}
	flag.StringVar(&addrs.SMTP, "smtp", env("BURROW_SMTP", ":25"), "SMTP (MX) listen address")
	flag.StringVar(&addrs.Submission, "submission", env("BURROW_SUBMISSION", ":587"), "SMTP submission (STARTTLS) listen address")
	flag.StringVar(&addrs.Submissions, "submissions", env("BURROW_SUBMISSIONS", ":465"), "SMTP submission (implicit TLS) listen address")
	flag.StringVar(&addrs.IMAP, "imap", env("BURROW_IMAP", ":993"), "IMAP (implicit TLS) listen address")
	flag.StringVar(&addrs.HTTP, "http", env("BURROW_HTTP", ":80"), "HTTP listen address")
	flag.StringVar(&addrs.HTTPS, "https", env("BURROW_HTTPS", ":443"), "HTTPS listen address")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.Open(ctx, *dataDir, addrs)
	if err != nil {
		slog.Error("startup failed", "err", err)
		os.Exit(1)
	}
	if err := a.StartMail(ctx); err != nil {
		slog.Error("cannot start mail servers", "err", err)
		os.Exit(1)
	}
	ws := web.New(a)
	if err := ws.Start(); err != nil {
		slog.Error("cannot start web server", "err", err)
		os.Exit(1)
	}
	slog.Info("Burrow started", "version", app.Version, "database", a.DB.Dialect().String())

	if !a.Store.SetupDone() {
		printSetupBanner(ctx, a)
	} else {
		slog.Info("admin console", "url", "https://"+a.Store.WebHost())
	}

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
	case why := <-a.Restart:
		slog.Info("restarting", "reason", why)
		time.Sleep(time.Second) // let the HTTP response go out
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws.Shutdown(shutdown)
	a.Close()
	a.DB.Close()
}

func printSetupBanner(ctx context.Context, a *app.App) {
	tok := a.EnsureSetupToken(ctx)
	host := a.Store.Get(store.KeyPublicIPv4)
	if host == "" {
		dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		v4, _ := a.DetectIPs(dctx)
		cancel()
		if v4 != nil {
			host = v4.String()
		} else {
			host = "<服务器 IP>"
		}
	}
	port := ""
	if _, p, err := net.SplitHostPort(a.Addrs.HTTP); err == nil && p != "80" {
		port = ":" + p
	}
	link := fmt.Sprintf("http://%s%s/setup?token=%s", host, port, tok)
	line := strings.Repeat("=", 72)
	fmt.Printf("\n%s\n  Burrow 还没有完成初始配置。用浏览器打开下面的链接开始设置：\n  Open this link to set up Burrow:\n\n    %s\n\n  这个链接只能用于初始配置，配置完成后自动失效。\n%s\n\n", line, link, line)
}

// healthcheck is used by the Docker HEALTHCHECK.
func healthcheck() int {
	addr := env("BURROW_HTTP", ":80")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/status", nil)
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	// After setup, port 80 redirects to HTTPS; any answer means alive.
	if resp.StatusCode >= 500 {
		return 1
	}
	return 0
}
