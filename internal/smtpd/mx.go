package smtpd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-smtp"

	"burrow/internal/delivery"
	"burrow/internal/inbound"
	"burrow/internal/mailstore"
	"burrow/internal/util"
)

// mxSession receives mail from other servers on port 25.
type mxSession struct {
	m     *Manager
	conn  *smtp.Conn
	ip    net.IP
	rdns  string
	from  string
	rcpts []mxRcpt
}

type mxRcpt struct {
	addr    string
	targets []delivery.Target
}

func (m *Manager) newMXSession(c *smtp.Conn) (smtp.Session, error) {
	ip := util.RemoteIP(c.Conn().RemoteAddr())
	if m.Limiter.Banned(ip) {
		return nil, errBanned
	}
	m.Watch.Seen(ip)
	s := &mxSession{m: m, conn: c, ip: ip}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if names, err := net.DefaultResolver.LookupAddr(ctx, ip.String()); err == nil && len(names) > 0 {
		s.rdns = strings.TrimSuffix(names[0], ".")
	}
	return s, nil
}

func (s *mxSession) Reset() {
	s.from = ""
	s.rcpts = nil
}

func (s *mxSession) Logout() error { return nil }

func (s *mxSession) Mail(from string, opts *smtp.MailOptions) error {
	if from != "" {
		if _, err := util.NormalizeAddress(from); err != nil {
			return smtpError(553, smtp.EnhancedCode{5, 1, 7}, "Invalid sender address")
		}
	}
	if opts != nil && opts.Size > s.m.Store.MaxMessageBytes() {
		return errSize
	}
	s.from = from
	return nil
}

func (s *mxSession) Rcpt(to string, opts *smtp.RcptOptions) error {
	ctx := context.Background()
	targets, err := s.m.Deliverer.Resolve(ctx, to)
	switch {
	case errors.Is(err, delivery.ErrNotLocal):
		return smtpError(550, smtp.EnhancedCode{5, 7, 1}, "Relaying denied")
	case errors.Is(err, delivery.ErrUnknownRecipient):
		return smtpError(550, smtp.EnhancedCode{5, 1, 1}, "No such user here")
	case errors.Is(err, delivery.ErrDisabled):
		return smtpError(550, smtp.EnhancedCode{5, 2, 1}, "Mailbox disabled")
	case err != nil:
		return errTemp
	}
	for _, t := range targets {
		if t.Mailbox != nil && t.Mailbox.QuotaBytes > 0 && t.Mailbox.UsedBytes >= t.Mailbox.QuotaBytes {
			return smtpError(452, smtp.EnhancedCode{4, 2, 2}, "Mailbox full")
		}
	}
	addr, _ := util.NormalizeAddress(to)
	s.rcpts = append(s.rcpts, mxRcpt{addr: addr, targets: targets})
	return nil
}

func (s *mxSession) Data(r io.Reader) error {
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
	if countReceived(h) > 40 {
		return smtpError(554, smtp.EnhancedCode{5, 4, 6}, "Mail loop detected")
	}

	mailHost := s.m.Store.MailHost()
	helo := s.conn.Hostname()
	res := inbound.Check(ctx, s.ip, helo, s.from, msg, mailHost)
	if res.Action == inbound.Reject {
		s.m.Events.Warn("smtp", "拒收来自 %s 的邮件（%s）：%s", s.from, s.ip, res.Reason)
		return smtpError(550, smtp.EnhancedCode{5, 7, 1}, res.Reason)
	}

	with := "ESMTP"
	if _, ok := s.conn.TLSConnectionState(); ok {
		with = "ESMTPS"
	}
	fromPart := fmt.Sprintf("%s (%s [%s])", helo, orUnknown(s.rdns), s.ip)
	id := util.RandomToken(6)
	rcptHint := ""
	if len(s.rcpts) == 1 {
		rcptHint = s.rcpts[0].addr
	}
	prefix := receivedHeader(fromPart, mailHost, with, id, rcptHint) + foldHeader("Authentication-Results", res.Header)
	local := append([]byte("Return-Path: <"+s.from+">\r\n"+prefix), msg...)
	forward := append([]byte(prefix), msg...)

	junk := res.Action == inbound.Junk
	delivered := map[int64]bool{}
	var failed int
	for _, rc := range s.rcpts {
		var locals []delivery.Target
		var exts []delivery.Target
		for _, t := range rc.targets {
			if t.Mailbox != nil {
				if delivered[t.Mailbox.ID] {
					continue
				}
				delivered[t.Mailbox.ID] = true
				locals = append(locals, t)
			} else {
				exts = append(exts, t)
			}
		}
		if err := s.m.Deliverer.Route(ctx, s.from, locals, local, junk, 0); err != nil {
			failed++
			if errors.Is(err, mailstore.ErrQuotaExceeded) && len(s.rcpts) == 1 {
				return smtpError(452, smtp.EnhancedCode{4, 2, 2}, "Mailbox full")
			}
		}
		if len(exts) > 0 {
			fwdFrom := delivery.ForwardSender(s.from, util.DomainOf(rc.addr))
			if err := s.m.Deliverer.Route(ctx, fwdFrom, exts, forward, false, 0); err != nil {
				failed++
			}
		}
	}
	if failed > 0 && failed == len(s.rcpts) {
		return errTemp
	}
	verdict := "收件箱"
	if junk {
		verdict = "垃圾邮件（" + res.Reason + "）"
	}
	s.m.Events.Info("smtp", "收到 %s → %s，放入%s", orEmpty(s.from), rcptList(s.rcpts), verdict)
	return nil
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func orEmpty(s string) string {
	if s == "" {
		return "<>"
	}
	return s
}

func rcptList(r []mxRcpt) string {
	var parts []string
	for _, x := range r {
		parts = append(parts, x.addr)
	}
	return strings.Join(parts, ", ")
}
