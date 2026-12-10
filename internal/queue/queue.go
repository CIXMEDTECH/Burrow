// Package queue delivers outgoing mail to remote servers, retrying on
// temporary failures and bouncing on permanent ones.
package queue

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"burrow/internal/events"
	"burrow/internal/store"
	"burrow/internal/util"
)

// MaxAge is how long a message is retried before it bounces.
const MaxAge = 5 * 24 * time.Hour

var retryDelays = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 4 * time.Hour, 6 * time.Hour,
}

// Queue is the outbound mail queue.
type Queue struct {
	Store  *store.Store
	Events *events.Log
	Dir    string
	// Bounce delivers a delivery status notification to a local sender.
	Bounce func(ctx context.Context, it *store.QueueItem, reason string, original []byte)

	kick    chan struct{}
	sem     chan struct{}
	running sync.WaitGroup
}

// New creates a queue that stores blobs in dir.
func New(st *store.Store, ev *events.Log, dir string) *Queue {
	return &Queue{Store: st, Events: ev, Dir: dir, kick: make(chan struct{}, 1), sem: make(chan struct{}, 10)}
}

// Enqueue stores msg (CRLF line endings, already signed) for delivery to
// each remote recipient.
func (q *Queue) Enqueue(ctx context.Context, from string, rcpts []string, msg []byte, senderMailboxID int64) error {
	if len(rcpts) == 0 {
		return nil
	}
	name := util.RandomToken(16) + ".eml"
	path := filepath.Join(q.Dir, name)
	if err := os.WriteFile(path, msg, 0o600); err != nil {
		return err
	}
	var items []*store.QueueItem
	for _, r := range rcpts {
		items = append(items, &store.QueueItem{MailFrom: from, RcptTo: r, Blob: name, Size: int64(len(msg)), SenderMailboxID: senderMailboxID})
	}
	if err := q.Store.Enqueue(ctx, items); err != nil {
		os.Remove(path)
		return err
	}
	q.Kick()
	return nil
}

// Kick wakes the worker.
func (q *Queue) Kick() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// Run processes the queue until ctx is cancelled.
func (q *Queue) Run(ctx context.Context) {
	q.Store.ResetSending(ctx)
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	purge := time.NewTicker(time.Hour)
	defer purge.Stop()
	for {
		q.process(ctx)
		select {
		case <-ctx.Done():
			q.running.Wait()
			return
		case <-tick.C:
		case <-q.kick:
		case <-purge.C:
			for _, b := range q.Store.PurgeFinishedQueue(ctx, time.Now().Add(-7*24*time.Hour).Unix()) {
				os.Remove(filepath.Join(q.Dir, b))
			}
		}
	}
}

func (q *Queue) process(ctx context.Context) {
	items, err := q.Store.ClaimDue(ctx, 50)
	if err != nil {
		q.Events.Error("queue", "读取发信队列失败: %v", err)
		return
	}
	for _, it := range items {
		q.sem <- struct{}{}
		q.running.Add(1)
		go func(it *store.QueueItem) {
			defer func() { <-q.sem; q.running.Done() }()
			q.deliver(ctx, it)
		}(it)
	}
}

// DeliveryError carries whether a failure is permanent.
type DeliveryError struct {
	Permanent bool
	Msg       string
}

func (e *DeliveryError) Error() string { return e.Msg }

func (q *Queue) deliver(ctx context.Context, it *store.QueueItem) {
	msg, err := os.ReadFile(filepath.Join(q.Dir, it.Blob))
	if err != nil {
		it.Status = store.QueueFailed
		it.LastError = "message file missing: " + err.Error()
		q.Store.UpdateQueueItem(ctx, it)
		return
	}
	it.Attempts++
	dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	derr := Send(dctx, q.Store.MailHost(), it.MailFrom, it.RcptTo, msg, q.Store.GetBool(store.KeyOutboundIPv6))
	cancel()
	if derr == nil {
		it.Status = store.QueueSent
		it.LastError = ""
		q.Store.UpdateQueueItem(ctx, it)
		q.Events.Info("queue", "已投递 %s → %s", it.MailFrom, it.RcptTo)
		return
	}
	var de *DeliveryError
	permanent := errors.As(derr, &de) && de.Permanent
	age := time.Since(time.Unix(it.CreatedAt, 0))
	it.LastError = derr.Error()
	if permanent || age > MaxAge {
		it.Status = store.QueueFailed
		q.Store.UpdateQueueItem(ctx, it)
		q.Events.Detail("warn", "queue", fmt.Sprintf("投递失败，已退信 %s → %s", it.MailFrom, it.RcptTo), derr.Error())
		if it.MailFrom != "" && q.Bounce != nil {
			q.Bounce(ctx, it, derr.Error(), msg)
		}
		return
	}
	d := retryDelays[len(retryDelays)-1]
	if it.Attempts-1 < len(retryDelays) {
		d = retryDelays[it.Attempts-1]
	}
	it.Status = store.QueueQueued
	it.NextAttemptAt = time.Now().Add(d).Unix()
	q.Store.UpdateQueueItem(ctx, it)
	q.Events.Detail("info", "queue", fmt.Sprintf("暂时无法投递，%s 后重试 %s → %s", d, it.MailFrom, it.RcptTo), derr.Error())
}

// RemoveBlob deletes a queue file.
func (q *Queue) RemoveBlob(name string) { os.Remove(filepath.Join(q.Dir, name)) }

// ReadBlob reads a queue file.
func (q *Queue) ReadBlob(name string) ([]byte, error) { return os.ReadFile(filepath.Join(q.Dir, name)) }

// LookupMX returns the hosts to try for domain, in order.
func LookupMX(ctx context.Context, domain string) ([]string, error) {
	mxs, err := net.DefaultResolver.LookupMX(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			// RFC 5321 implicit MX: the domain itself, if it has an address.
			if _, aerr := net.DefaultResolver.LookupIPAddr(ctx, domain); aerr != nil {
				return nil, &DeliveryError{Permanent: true, Msg: "domain " + domain + " has no mail server (no MX or A record)"}
			}
			return []string{domain}, nil
		}
		return nil, &DeliveryError{Msg: "DNS lookup for " + domain + " failed: " + err.Error()}
	}
	if len(mxs) == 1 && (mxs[0].Host == "." || mxs[0].Host == "") {
		return nil, &DeliveryError{Permanent: true, Msg: "domain " + domain + " does not accept mail (null MX)"}
	}
	sort.SliceStable(mxs, func(i, j int) bool {
		if mxs[i].Pref == mxs[j].Pref {
			return rand.Intn(2) == 0
		}
		return mxs[i].Pref < mxs[j].Pref
	})
	var hosts []string
	for _, mx := range mxs {
		hosts = append(hosts, strings.TrimSuffix(mx.Host, "."))
	}
	return hosts, nil
}

// Send delivers msg to one recipient over SMTP port 25. Without ipv6 it
// only connects over IPv4; with it, IPv6 is preferred where both work.
func Send(ctx context.Context, helo, from, rcpt string, msg []byte, ipv6 bool) error {
	network := "tcp4"
	if ipv6 {
		network = "tcp"
	}
	domain := util.DomainOf(rcpt)
	if domain == "" {
		return &DeliveryError{Permanent: true, Msg: "invalid recipient address " + rcpt}
	}
	hosts, err := LookupMX(ctx, domain)
	if err != nil {
		return err
	}
	var lastErr error
	for _, host := range hosts {
		err := sendTo(ctx, network, host, helo, from, rcpt, msg, true)
		if err == nil {
			return nil
		}
		var de *DeliveryError
		if errors.As(err, &de) && de.Permanent {
			return err
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return lastErr
}

type tlsFailure struct{ error }

func sendTo(ctx context.Context, network, host, helo, from, rcpt string, msg []byte, tryTLS bool) error {
	d := net.Dialer{Timeout: 30 * time.Second}
	conn, err := d.DialContext(ctx, network, net.JoinHostPort(host, "25"))
	if err != nil {
		return &DeliveryError{Msg: fmt.Sprintf("%s: connect failed: %v", host, err)}
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return smtpErr(host, err)
	}
	defer c.Close()
	if err := c.Hello(helo); err != nil {
		return smtpErr(host, err)
	}
	if ok, _ := c.Extension("STARTTLS"); ok && tryTLS {
		// Opportunistic TLS, like most MTAs: encrypt even if the
		// certificate cannot be verified.
		if err := c.StartTLS(&tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}); err != nil {
			c.Close()
			return sendTo(ctx, network, host, helo, from, rcpt, msg, false)
		}
	}
	if err := c.Mail(from); err != nil {
		return smtpErr(host, err)
	}
	if err := c.Rcpt(rcpt); err != nil {
		return smtpErr(host, err)
	}
	w, err := c.Data()
	if err != nil {
		return smtpErr(host, err)
	}
	if _, err := w.Write(msg); err != nil {
		return smtpErr(host, err)
	}
	if err := w.Close(); err != nil {
		return smtpErr(host, err)
	}
	c.Quit()
	return nil
}

func smtpErr(host string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) {
		return &DeliveryError{Permanent: te.Code >= 500, Msg: fmt.Sprintf("%s said: %d %s", host, te.Code, te.Msg)}
	}
	return &DeliveryError{Msg: fmt.Sprintf("%s: %v", host, err)}
}

// BuildDSN creates a bounce message (RFC 3464) for a failed delivery.
func BuildDSN(mailHost, to string, it *store.QueueItem, reason string, original []byte) []byte {
	boundary := "burrow-" + util.RandomToken(8)
	headers := original
	if i := bytes.Index(original, []byte("\r\n\r\n")); i >= 0 {
		headers = original[:i+2]
	}
	var b bytes.Buffer
	now := time.Now()
	fmt.Fprintf(&b, "From: Mail Delivery System <MAILER-DAEMON@%s>\r\n", mailHost)
	fmt.Fprintf(&b, "To: <%s>\r\n", to)
	fmt.Fprintf(&b, "Subject: =?UTF-8?B?%s?=\r\n", b64("邮件无法送达 / Undelivered Mail Returned to Sender"))
	fmt.Fprintf(&b, "Date: %s\r\n", now.Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", util.RandomToken(12), mailHost)
	fmt.Fprintf(&b, "Auto-Submitted: auto-replied\r\n")
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "Content-Type: multipart/report; report-type=delivery-status; boundary=\"%s\"\r\n\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n", boundary)
	fmt.Fprintf(&b, "你发给 %s 的邮件无法送达，已经停止重试。\r\n", it.RcptTo)
	fmt.Fprintf(&b, "Your message to %s could not be delivered.\r\n\r\n", it.RcptTo)
	fmt.Fprintf(&b, "原因 / Reason:\r\n  %s\r\n\r\n", strings.ReplaceAll(reason, "\n", "\r\n  "))
	fmt.Fprintf(&b, "--%s\r\nContent-Type: message/delivery-status\r\n\r\n", boundary)
	fmt.Fprintf(&b, "Reporting-MTA: dns; %s\r\nArrival-Date: %s\r\n\r\n", mailHost, time.Unix(it.CreatedAt, 0).Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Final-Recipient: rfc822; %s\r\nAction: failed\r\nStatus: 5.0.0\r\nDiagnostic-Code: smtp; %s\r\n\r\n", it.RcptTo, strings.ReplaceAll(reason, "\n", " "))
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/rfc822-headers\r\n\r\n", boundary)
	b.Write(headers)
	fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
	return b.Bytes()
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
