// Package smtpd runs the SMTP servers: inbound MX on port 25 and message
// submission on ports 465 (implicit TLS) and 587 (STARTTLS).
package smtpd

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"burrow/internal/auth"
	"burrow/internal/delivery"
	"burrow/internal/events"
	"burrow/internal/netwatch"
	"burrow/internal/store"
)

var errTooLarge = errors.New("message too large")

// Deps are the services the SMTP servers use.
type Deps struct {
	Store     *store.Store
	Auth      *auth.Authenticator
	Limiter   *auth.Limiter
	Watch     *netwatch.Watch // counts MX clients by address kind; may be nil
	Deliverer *delivery.Deliverer
	Events    *events.Log
	TLSConfig func() *tls.Config
	Signer    func(ctx context.Context, msg []byte, fromDomain string) []byte
}

// Manager owns the SMTP listeners and can restart them, e.g. after the
// mail hostname changes.
type Manager struct {
	Deps
	MXAddr, SubmissionAddr, SubmissionsAddr string

	mu      sync.Mutex
	servers []*smtp.Server
}

// Start opens the listeners.
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startLocked()
}

func (m *Manager) startLocked() error {
	host := m.Store.MailHost()
	if host == "" {
		host = "localhost"
	}
	tlsCfg := m.TLSConfig()
	mk := func(be smtp.Backend) *smtp.Server {
		s := smtp.NewServer(be)
		s.Domain = host
		s.ReadTimeout = 5 * time.Minute
		s.WriteTimeout = 5 * time.Minute
		s.MaxMessageBytes = m.Store.MaxMessageBytes()
		s.MaxRecipients = 100
		s.MaxLineLength = 4000
		s.TLSConfig = tlsCfg
		s.ErrorLog = log.New(log.Writer(), "smtp: ", 0)
		return s
	}

	mx := mk(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return m.newMXSession(c) }))
	sub := mk(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return m.newSubmissionSession(c) }))
	subs := mk(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return m.newSubmissionSession(c) }))

	type l struct {
		addr string
		srv  *smtp.Server
		tls  bool
	}
	var started []*smtp.Server
	for _, x := range []l{{m.MXAddr, mx, false}, {m.SubmissionAddr, sub, false}, {m.SubmissionsAddr, subs, true}} {
		if x.addr == "" {
			continue
		}
		ln, err := net.Listen("tcp", x.addr)
		if err != nil {
			for _, s := range started {
				s.Close()
			}
			return err
		}
		if x.tls {
			ln = tls.NewListener(ln, tlsCfg)
		}
		srv := x.srv
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				m.Events.Error("smtp", "SMTP 服务停止: %v", err)
			}
		}()
		started = append(started, srv)
	}
	m.servers = started
	return nil
}

// Restart closes and reopens all listeners.
func (m *Manager) Restart() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.Close()
	}
	m.servers = nil
	return m.startLocked()
}

// Close stops all listeners.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		s.Close()
	}
	m.servers = nil
}

func smtpError(code int, enh smtp.EnhancedCode, msg string) *smtp.SMTPError {
	return &smtp.SMTPError{Code: code, EnhancedCode: enh, Message: msg}
}

var (
	errBanned   = smtpError(421, smtp.EnhancedCode{4, 7, 0}, "Too many failed attempts from your address, try again later")
	errAuthFail = smtpError(535, smtp.EnhancedCode{5, 7, 8}, "Authentication failed")
	errAuthReq  = smtpError(530, smtp.EnhancedCode{5, 7, 0}, "Authentication required")
	errSize     = smtpError(552, smtp.EnhancedCode{5, 3, 4}, "Message too big")
	errTemp     = smtpError(451, smtp.EnhancedCode{4, 3, 0}, "Temporary server error, please try again later")
)

// loginServer implements the SASL LOGIN mechanism, still used by Outlook.
type loginServer struct {
	state int
	user  string
	auth  func(user, pass string) error
}

func (s *loginServer) Next(resp []byte) ([]byte, bool, error) {
	switch s.state {
	case 0:
		if len(resp) > 0 {
			s.user = string(resp)
			s.state = 2
			return []byte("Password:"), false, nil
		}
		s.state = 1
		return []byte("Username:"), false, nil
	case 1:
		s.user = string(resp)
		s.state = 2
		return []byte("Password:"), false, nil
	default:
		return nil, true, s.auth(s.user, string(resp))
	}
}

var _ sasl.Server = (*loginServer)(nil)
