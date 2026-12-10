package smtpd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"burrow/internal/auth"
	"burrow/internal/delivery"
	"burrow/internal/store"
	"burrow/internal/util"
)

// submissionSession accepts mail from signed-in users for relay.
type submissionSession struct {
	m     *Manager
	conn  *smtp.Conn
	ip    net.IP
	user  *store.Mailbox
	from  string
	rcpts []string
}

func (m *Manager) newSubmissionSession(c *smtp.Conn) (smtp.Session, error) {
	ip := util.RemoteIP(c.Conn().RemoteAddr())
	if m.Limiter.Banned(ip) {
		return nil, errBanned
	}
	return &submissionSession{m: m, conn: c, ip: ip}, nil
}

func (s *submissionSession) AuthMechanisms() []string { return []string{sasl.Plain, sasl.Login} }

func (s *submissionSession) Auth(mech string) (sasl.Server, error) {
	check := func(username, password string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		mb, err := s.m.Auth.Authenticate(ctx, auth.ProtoSMTP, s.ip, username, password)
		switch {
		case errors.Is(err, auth.ErrBanned):
			return errBanned
		case errors.Is(err, auth.ErrNeedAppPass):
			return smtpError(535, smtp.EnhancedCode{5, 7, 8}, "Two-step verification is on: sign in with an app password")
		case err != nil:
			return errAuthFail
		}
		s.user = mb
		return nil
	}
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(identity, username, password string) error {
			if identity != "" && identity != username {
				return errAuthFail
			}
			return check(username, password)
		}), nil
	case sasl.Login:
		return &loginServer{auth: check}, nil
	}
	return nil, smtp.ErrAuthUnknownMechanism
}

func (s *submissionSession) Reset() {
	s.from = ""
	s.rcpts = nil
}

func (s *submissionSession) Logout() error { return nil }

// allowedSenders returns the addresses the user may send as: their own
// address and aliases that deliver to them.
func (s *submissionSession) allowedSenders(ctx context.Context) map[string]bool {
	own := s.user.Address()
	out := map[string]bool{own: true}
	aliases, _ := s.m.Store.AliasesTargeting(ctx, own)
	for _, a := range aliases {
		out[a.Address()] = true
	}
	return out
}

func (s *submissionSession) mayUse(ctx context.Context, addr string) bool {
	n, err := util.NormalizeAddress(addr)
	if err != nil {
		return false
	}
	allowed := s.allowedSenders(ctx)
	if allowed[n] {
		return true
	}
	// user+tag@domain
	if local, domain, err := util.SplitAddress(n); err == nil {
		if i := strings.IndexByte(local, '+'); i > 0 && allowed[local[:i]+"@"+domain] {
			return true
		}
	}
	return false
}

func (s *submissionSession) Mail(from string, opts *smtp.MailOptions) error {
	if s.user == nil {
		return errAuthReq
	}
	if from == "" || !s.mayUse(context.Background(), from) {
		return smtpError(553, smtp.EnhancedCode{5, 7, 1}, fmt.Sprintf("You are not allowed to send as <%s>", from))
	}
	if opts != nil && opts.Size > s.m.Store.MaxMessageBytes() {
		return errSize
	}
	s.from, _ = util.NormalizeAddress(from)
	return nil
}

func (s *submissionSession) Rcpt(to string, opts *smtp.RcptOptions) error {
	if s.user == nil {
		return errAuthReq
	}
	n, err := util.NormalizeAddress(to)
	if err != nil {
		return smtpError(553, smtp.EnhancedCode{5, 1, 3}, "Invalid recipient address")
	}
	s.rcpts = append(s.rcpts, n)
	return nil
}

func (s *submissionSession) Data(r io.Reader) error {
	if s.user == nil {
		return errAuthReq
	}
	ctx := context.Background()
	msg, err := readMessage(r, s.m.Store.MaxMessageBytes())
	if errors.Is(err, errTooLarge) {
		return errSize
	} else if err != nil {
		return err
	}
	h, err := parseHeader(msg)
	if err != nil {
		return smtpError(554, smtp.EnhancedCode{5, 6, 0}, "Malformed message header")
	}
	froms, err := h.AddressList("From")
	if err != nil || len(froms) == 0 {
		return smtpError(554, smtp.EnhancedCode{5, 6, 0}, "Missing or invalid From header")
	}
	for _, f := range froms {
		if !s.mayUse(ctx, f.Address) {
			return smtpError(553, smtp.EnhancedCode{5, 7, 1}, fmt.Sprintf("You are not allowed to send as <%s>", f.Address))
		}
	}

	mailHost := s.m.Store.MailHost()
	var extra string
	if !h.Has("Date") {
		extra += "Date: " + time.Now().Format(time.RFC1123Z) + "\r\n"
	}
	if !h.Has("Message-Id") {
		extra += fmt.Sprintf("Message-ID: <%s@%s>\r\n", util.RandomToken(16), util.DomainOf(froms[0].Address))
	}
	// The client's IP address is left out of the Received header on
	// purpose: it would reveal the user's location to every recipient.
	with := "ESMTPSA"
	msg = append([]byte(receivedHeader("", mailHost, with, util.RandomToken(6), "")+extra), msg...)
	msg = s.m.Signer(ctx, msg, util.DomainOf(froms[0].Address))

	var locals, remote []delivery.Target
	var remoteAddrs []string
	for _, rc := range s.rcpts {
		targets, err := s.m.Deliverer.Resolve(ctx, rc)
		switch {
		case errors.Is(err, delivery.ErrNotLocal):
			remoteAddrs = append(remoteAddrs, rc)
			continue
		case err != nil:
			// Unknown local recipient: bounce right away.
			return smtpError(550, smtp.EnhancedCode{5, 1, 1}, fmt.Sprintf("No such user here: <%s>", rc))
		}
		for _, t := range targets {
			if t.Mailbox != nil {
				locals = append(locals, t)
			} else {
				remote = append(remote, t)
			}
		}
	}
	for _, t := range remote {
		remoteAddrs = append(remoteAddrs, t.External)
	}
	if len(locals) > 0 {
		local := append([]byte("Return-Path: <"+s.from+">\r\n"), msg...)
		if err := s.m.Deliverer.Route(ctx, s.from, locals, local, false, s.user.ID); err != nil {
			s.m.Events.Warn("smtp", "%s 发出的邮件本地投递部分失败: %v", s.user.Address(), err)
		}
	}
	if len(remoteAddrs) > 0 {
		if err := s.m.Deliverer.Queue.Enqueue(ctx, s.from, dedupe(remoteAddrs), msg, s.user.ID); err != nil {
			return errTemp
		}
	}
	s.m.Events.Info("smtp", "%s 发信 → %s", s.user.Address(), strings.Join(s.rcpts, ", "))
	return nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
