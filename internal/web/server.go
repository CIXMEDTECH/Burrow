// Package web serves the setup wizard, the admin console and its JSON API
// on ports 80 and 443.
package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"burrow/internal/app"
	"burrow/internal/db"
	"burrow/internal/store"
	"burrow/internal/util"
	webui "burrow/web"
)

// Server is the HTTP side of Burrow.
type Server struct {
	App *app.App
	ui  fs.FS
	// CloudflareAPI overrides the Cloudflare API endpoint (tests).
	CloudflareAPI string

	http, https *http.Server
}

// New creates the web server.
func New(a *app.App) *Server {
	return &Server{App: a, ui: webui.Dist()}
}

// Start listens on the HTTP and HTTPS addresses.
func (s *Server) Start() error {
	mux := s.routes()
	errLog := log.New(io.Discard, "", 0)

	s.http = &http.Server{
		Addr:              s.App.Addrs.HTTP,
		Handler:           s.App.TLS.HTTPHandler(s.httpHandler(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          errLog,
	}
	s.https = &http.Server{
		Addr:              s.App.Addrs.HTTPS,
		Handler:           s.App.TLS.HTTPHandler(s.httpsHandler(mux)),
		TLSConfig:         s.App.TLS.WebTLSConfig(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          errLog,
	}
	lnHTTP, err := net.Listen("tcp", s.http.Addr)
	if err != nil {
		return err
	}
	lnHTTPS, err := net.Listen("tcp", s.https.Addr)
	if err != nil {
		lnHTTP.Close()
		return err
	}
	go s.http.Serve(lnHTTP)
	go s.https.ServeTLS(lnHTTPS, "", "")
	return nil
}

// Shutdown stops the servers.
func (s *Server) Shutdown(ctx context.Context) {
	if s.http != nil {
		s.http.Shutdown(ctx)
	}
	if s.https != nil {
		s.https.Shutdown(ctx)
	}
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.ToLower(host)
	}
	return strings.ToLower(h)
}

// httpHandler serves port 80. Before setup (or while the web hostname has
// no certificate yet) the console works over plain HTTP; afterwards every
// request is redirected to HTTPS. Behind a trusted proxy, requests that
// are already HTTPS at the proxy are served as they are, and with the
// user's own reverse proxy plain HTTP is allowed too.
func (s *Server) httpHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := s.App.Store
		web := st.WebHost()
		// Mail clients look for their settings over plain HTTP too.
		if isAutoconfigPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.fromProxy(r) && (s.isHTTPS(r) || st.ProxyMode() == store.ProxyCustom) {
			next.ServeHTTP(w, r)
			return
		}
		// A local proxy that already speaks HTTPS to the browser (with the
		// access mode not set to it) would bounce the redirect back here
		// forever; serve the request instead.
		if st.SetupDone() && web != "" && s.App.TLS.HasCert(web) && !localProxyHTTPS(r) {
			http.Redirect(w, r, "https://"+web+r.URL.RequestURI(), http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// httpsHandler serves port 443: the console on the web hostname, a
// redirect from the mail hostname.
func (s *Server) httpsHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := s.App.Store
		host := hostOnly(r.Host)
		web := st.WebHost()
		if web != "" && host == st.MailHost() && host != web && !strings.HasPrefix(r.URL.Path, "/.well-known/") && !isAutoconfigPath(r.URL.Path) {
			http.Redirect(w, r, "https://"+web+r.URL.RequestURI(), http.StatusFound)
			return
		}
		if web != "" && host == web && s.App.TLS.HasCert(web) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.setupRoutes(mux)
	s.authRoutes(mux)
	s.accountRoutes(mux)
	s.mailRoutes(mux)
	s.adminRoutes(mux)
	s.impersonateRoutes(mux)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "没有这个接口")
	})
	mux.HandleFunc("GET /mail/config-v1.1.xml", s.handleAutoconfig)
	mux.HandleFunc("GET /.well-known/autoconfig/mail/config-v1.1.xml", s.handleAutoconfig)
	mux.Handle("/", s.static())
	return securityHeaders(csrf(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// csrf requires a custom header on state-changing API calls. Browsers
// cannot send it cross-site without a CORS preflight, which we never allow.
func csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Burrow-Request") != "1" {
				writeError(w, http.StatusForbidden, "请求缺少安全标头")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// static serves the embedded single-page app.
func (s *Server) static() http.Handler {
	files := http.FileServer(http.FS(s.ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if f, err := s.ui.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.ui, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, "Burrow 的网页界面没有编译进这个程序。请用 Dockerfile 构建，或先在 web/ 目录运行 npm run build。\n")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := s.App.Store
	web := st.WebHost()
	writeJSON(w, map[string]any{
		"setup_done": st.SetupDone(),
		"web_host":   web,
		"mail_host":  st.MailHost(),
		"https":      s.isHTTPS(r),
		"web_cert":   web != "" && s.App.TLS.HasCert(web),
		"version":    app.Version,
	})
}

// ---- JSON helpers ----

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(apiError{Error: msg})
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "找不到")
	case errors.Is(err, app.ErrExists):
		writeError(w, http.StatusConflict, "已经存在")
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return errors.New("请求格式不对")
	}
	return nil
}

func tokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return util.HexString(sum[:])
}

func constantEq(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var _ = store.KeySetupDone
