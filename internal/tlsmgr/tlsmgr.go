// Package tlsmgr obtains and renews Let's Encrypt certificates for the mail
// and web hostnames, and falls back to a self-signed certificate until a
// real one is available.
package tlsmgr

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/cloudflare"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"burrow/internal/events"
	"burrow/internal/store"
)

// Status describes a hostname's certificate.
type Status struct {
	Host     string    `json:"host"`
	State    string    `json:"state"` // none, obtaining, ok, failed
	Error    string    `json:"error,omitempty"`
	Hint     string    `json:"hint,omitempty"` // what to do about Error, in plain words
	NotAfter time.Time `json:"not_after,omitempty"`
	Issuer   string    `json:"issuer,omitempty"`
}

// Manager manages certificates.
type Manager struct {
	Store  *store.Store
	Events *events.Log
	Dir    string

	cache  *certmagic.Cache
	cfg    atomic.Pointer[certmagic.Config]
	issuer atomic.Pointer[certmagic.ACMEIssuer]

	mu       sync.Mutex
	stop     context.CancelFunc // cancels the running obtain attempts
	managed  []string
	status   map[string]*Status
	fallback map[string]*tls.Certificate
}

// New creates a manager storing certificates in dir.
func New(st *store.Store, ev *events.Log, dir string) *Manager {
	m := &Manager{Store: st, Events: ev, Dir: dir, status: map[string]*Status{}, fallback: map[string]*tls.Certificate{}}
	m.cache = certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return m.cfg.Load(), nil },
		Logger:           quietLogger(),
	})
	m.configure()
	return m
}

// quietLogger keeps certmagic's own log to warnings and errors; progress
// is reported through events instead.
func quietLogger() *zap.Logger {
	logCfg := zap.NewProductionConfig()
	logCfg.Level = zap.NewAtomicLevelAt(zapcore.WarnLevel)
	logger, err := logCfg.Build()
	if err != nil {
		return zap.NewNop()
	}
	return logger
}

func (m *Manager) configure() {
	logger := quietLogger()
	cfg := certmagic.New(m.cache, certmagic.Config{
		Storage: &certmagic.FileStorage{Path: m.Dir},
		Logger:  logger,
		OnEvent: m.onEvent,
	})
	tmpl := certmagic.ACMEIssuer{
		CA:     certmagic.LetsEncryptProductionCA,
		TestCA: certmagic.LetsEncryptStagingCA,
		Email:  m.Store.Get(store.KeyACMEEmail),
		Agreed: true,
		Logger: logger,
	}
	if m.Store.Get(store.KeyACMECA) == "staging" {
		tmpl.CA = certmagic.LetsEncryptStagingCA
	}
	applyChallenges(&tmpl, m.Store.Get(store.KeyCFToken), m.Store.ProxyMode())
	issuer := certmagic.NewACMEIssuer(cfg, tmpl)
	cfg.Issuers = []certmagic.Issuer{issuer}
	m.cfg.Store(cfg)
	m.issuer.Store(issuer)
}

// applyChallenges picks how Let's Encrypt checks that we own a host name.
// With a Cloudflare token only DNS validation is used (certmagic then
// turns the other challenges off). Behind the user's own reverse proxy,
// port 443 belongs to the proxy, so TLS-ALPN can never reach Burrow; only
// HTTP validation (which the proxy can forward) is left.
func applyChallenges(tmpl *certmagic.ACMEIssuer, cfToken, proxyMode string) {
	if cfToken != "" {
		tmpl.DNS01Solver = &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
			DNSProvider: &cloudflare.Provider{APIToken: cfToken},
		}}
		tmpl.DisableHTTPChallenge = true
		tmpl.DisableTLSALPNChallenge = true
		return
	}
	if proxyMode == store.ProxyCustom {
		tmpl.DisableTLSALPNChallenge = true
	}
}

func (m *Manager) setStatus(host, state, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.status[host]
	if st == nil {
		st = &Status{Host: host}
		m.status[host] = st
	}
	st.State = state
	st.Error = errMsg
	st.Hint = ""
	if errMsg != "" {
		st.Hint = Explain(host, errMsg, m.Store.Get(store.KeyCFToken) != "", m.Store.ProxyMode() == store.ProxyCustom)
	}
}

func (m *Manager) onEvent(ctx context.Context, event string, data map[string]any) error {
	id, _ := data["identifier"].(string)
	switch event {
	case "cert_obtaining":
		m.setStatus(id, "obtaining", "")
	case "cert_obtained":
		m.setStatus(id, "ok", "")
		m.Events.Info("tls", "已获得 %s 的证书", id)
	case "cert_failed":
		msg := fmt.Sprint(data["error"])
		if ctx.Err() != nil || strings.Contains(msg, context.Canceled.Error()) {
			// An attempt we stopped because the settings changed.
			return nil
		}
		m.setStatus(id, "failed", msg)
		title := "申请 " + id + " 的证书失败"
		if h := m.HostStatus(id).Hint; h != "" {
			title += "：" + h
		}
		m.Events.Detail("error", "tls", title, msg)
	}
	return nil
}

// Reconfigure rebuilds the ACME settings (after a change of CA, DNS token
// or access mode) and starts over for hosts, or for the current host
// names if hosts is nil. Attempts still running with the old settings are
// stopped, so they can't keep failing with a challenge that no longer
// applies.
func (m *Manager) Reconfigure(ctx context.Context, hosts []string) {
	m.configure()
	m.mu.Lock()
	if hosts == nil {
		hosts = append([]string{}, m.managed...)
	}
	m.managed = nil
	m.mu.Unlock()
	m.Manage(ctx, hosts)
}

// Manage starts obtaining and renewing certificates for hosts. Nothing
// happens if hosts are already managed with the current settings.
func (m *Manager) Manage(ctx context.Context, hosts []string) {
	var clean []string
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" && strings.Contains(h, ".") {
			clean = append(clean, h)
		}
	}
	sort.Strings(clean)
	m.mu.Lock()
	same := strings.Join(clean, ",") == strings.Join(m.managed, ",")
	m.managed = clean
	acmeOff := os.Getenv("BURROW_ACME") == "off"
	for _, h := range clean {
		if m.status[h] == nil && !acmeOff {
			m.status[h] = &Status{Host: h, State: "obtaining"}
		}
	}
	if same || len(clean) == 0 || acmeOff {
		m.mu.Unlock()
		return
	}
	// Stop earlier attempts: certmagic keeps retrying a failed obtain for
	// up to 30 days with the settings it started with.
	if m.stop != nil {
		m.stop()
	}
	run, stop := context.WithCancel(context.Background())
	m.stop = stop
	for _, h := range clean {
		if st := m.status[h]; st != nil && st.State == "failed" {
			st.State, st.Error, st.Hint = "obtaining", "", ""
		}
	}
	m.mu.Unlock()
	if err := m.cfg.Load().ManageAsync(run, clean); err != nil {
		m.Events.Error("tls", "证书管理启动失败: %v", err)
	}
}

// Stop cancels running attempts (shutdown).
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
}

// Status returns the state of each managed host.
func (m *Manager) Status() []Status {
	m.mu.Lock()
	hosts := append([]string{}, m.managed...)
	m.mu.Unlock()
	var out []Status
	for _, h := range hosts {
		out = append(out, m.HostStatus(h))
	}
	return out
}

// HostStatus returns the state of one host.
func (m *Manager) HostStatus(host string) Status {
	st := Status{Host: host, State: "none"}
	m.mu.Lock()
	if s := m.status[host]; s != nil {
		st = *s
	}
	m.mu.Unlock()
	for _, c := range m.cache.AllMatchingCertificates(host) {
		if c.Leaf != nil && time.Now().Before(c.Leaf.NotAfter) {
			st.State = "ok"
			st.Error = ""
			st.NotAfter = c.Leaf.NotAfter
			st.Issuer = c.Leaf.Issuer.CommonName
			if c.Leaf.Issuer.Organization != nil {
				st.Issuer = strings.Join(c.Leaf.Issuer.Organization, " ") + " " + c.Leaf.Issuer.CommonName
			}
			break
		}
	}
	return st
}

// HasCert reports whether a real certificate is available for host.
func (m *Manager) HasCert(host string) bool { return m.HostStatus(host).State == "ok" }

// HTTPHandler serves ACME HTTP-01 challenges and passes everything else on.
func (m *Manager) HTTPHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.issuer.Load().HandleHTTPChallenge(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Manager) getCertificate(defaultHost func() string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		h := *hello
		if h.ServerName == "" {
			h.ServerName = defaultHost()
		}
		if cert, err := m.cfg.Load().GetCertificate(&h); err == nil {
			return cert, nil
		}
		return m.selfSigned(h.ServerName)
	}
}

// WebTLSConfig is used on port 443.
func (m *Manager) WebTLSConfig() *tls.Config {
	base := m.cfg.Load().TLSConfig()
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     base.NextProtos,
		GetCertificate: m.getCertificate(m.Store.WebHost),
	}
}

// MailTLSConfig is used for SMTP and IMAP.
func (m *Manager) MailTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: m.getCertificate(m.Store.MailHost),
	}
}

func (m *Manager) selfSigned(host string) (*tls.Certificate, error) {
	if host == "" {
		host = "localhost"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.fallback[host]; c != nil {
		return c, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host, Organization: []string{"Burrow self-signed"}},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	c := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	m.fallback[host] = c
	return c, nil
}
