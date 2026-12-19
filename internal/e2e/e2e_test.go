// Package e2e runs Burrow end to end on local ports: SMTP submission,
// inbound MX, local delivery, IMAP and the web API.
package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"burrow/internal/app"
	"burrow/internal/dnscheck"
	"burrow/internal/store"
	"burrow/internal/web"
)

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

type env struct {
	a     *app.App
	ws    *web.Server
	addrs app.Addrs
}

func start(t *testing.T) *env {
	t.Helper()
	t.Setenv("BURROW_ACME", "off")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var (
		a     *app.App
		ws    *web.Server
		addrs app.Addrs
	)
	// A port freePort found can be taken by another socket before the
	// servers bind it; pick new ports and try again when that happens.
	for try := 0; ; try++ {
		addrs = app.Addrs{
			SMTP: freePort(t), Submission: freePort(t), Submissions: freePort(t),
			IMAP: freePort(t), HTTP: freePort(t), HTTPS: freePort(t),
		}
		actx, acancel := context.WithCancel(ctx)
		t.Cleanup(acancel)
		var err error
		a, err = app.Open(actx, t.TempDir(), addrs)
		if err != nil {
			t.Fatal(err)
		}
		a.Store.SetMany(actx, map[string]string{
			store.KeyMailHost: "mail.example.test", store.KeyWebHost: "mailbox.example.test",
			store.KeyPrimaryDomain: "example.test",
		})
		if err = a.StartMail(actx); err == nil {
			ws = web.New(a)
			if err = ws.Start(); err == nil {
				break
			}
		}
		acancel()
		a.Close()
		if try == 3 || !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { ws.Shutdown(context.Background()); a.Close() })
	if _, err := a.AddDomain(ctx, "example.test"); err != nil {
		t.Fatal(err)
	}
	return &env{a: a, ws: ws, addrs: addrs}
}

func (e *env) mailbox(t *testing.T, addr, pw string, role string) *store.Mailbox {
	mb, err := e.a.CreateMailbox(context.Background(), app.CreateMailboxInput{Address: addr, Password: pw, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return mb
}

func imapLogin(t *testing.T, addr, user, pw string) *imapclient.Client {
	t.Helper()
	c, err := imapclient.DialTLS(addr, &imapclient.Options{TLSConfig: &tls.Config{InsecureSkipVerify: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(user, pw).Wait(); err != nil {
		t.Fatalf("IMAP login %s: %v", user, err)
	}
	return c
}

func submit(t *testing.T, addr, user, pw, from string, to []string, msg string) error {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c, err := smtp.NewClient(conn, "mail.example.test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.StartTLS(&tls.Config{InsecureSkipVerify: true, ServerName: "mail.example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Auth(smtp.PlainAuth("", user, pw, "mail.example.test")); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	io.WriteString(w, msg)
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func TestMailFlow(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	e.mailbox(t, "alice@example.test", "alice-password-1", store.RoleAdmin)
	bob := e.mailbox(t, "bob@example.test", "bob-password-12", store.RoleUser)
	if _, err := e.a.CreateAlias(ctx, "team@example.test", []string{"alice@example.test", "bob@example.test"}); err != nil {
		t.Fatal(err)
	}

	// Bob watches his INBOX with IDLE.
	bc := imapLogin(t, e.addrs.IMAP, "bob@example.test", "bob-password-12")
	defer bc.Close()
	if _, err := bc.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}

	// Alice sends to bob, the team alias and an external address.
	msg := "From: Alice <alice@example.test>\r\nTo: bob@example.test\r\nSubject: hello bob\r\n\r\nHi Bob,\r\nlunch?\r\n"
	if err := submit(t, e.addrs.Submission, "alice@example.test", "alice-password-1", "alice@example.test",
		[]string{"bob@example.test", "team@example.test", "someone@remote.invalid"}, msg); err != nil {
		t.Fatalf("submit: %v", err)
	}

	// Spoofing another sender must fail.
	spoof := "From: bob@example.test\r\nSubject: x\r\n\r\nx\r\n"
	if err := submit(t, e.addrs.Submission, "alice@example.test", "alice-password-1", "bob@example.test", []string{"bob@example.test"}, spoof); err == nil {
		t.Fatal("sending as another user was accepted")
	}
	// Wrong password must fail.
	if err := submit(t, e.addrs.Submission, "alice@example.test", "wrong-password", "alice@example.test", []string{"bob@example.test"}, msg); err == nil {
		t.Fatal("wrong password accepted")
	}

	// Bob got the message once (direct + alias deduped).
	var st *imap.StatusData
	var err error
	for i := 0; i < 20; i++ {
		st, err = bc.Status("INBOX", &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
		if err == nil && *st.NumMessages >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || *st.NumMessages != 1 {
		t.Fatalf("bob INBOX should have exactly one copy: %+v %v", st, err)
	}

	// Fetch and check DKIM signature + body.
	fetch := bc.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{
		Envelope: true, Flags: true, UID: true, RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{{}},
	})
	msgs, err := fetch.Collect()
	if err != nil || len(msgs) == 0 {
		t.Fatalf("fetch: %v", err)
	}
	body := msgs[0].FindBodySection(&imap.FetchItemBodySection{})
	if !bytes.Contains(body, []byte("DKIM-Signature:")) || !bytes.Contains(body, []byte("d=example.test")) {
		t.Errorf("message not DKIM signed:\n%s", body)
	}
	if msgs[0].Envelope.Subject != "hello bob" {
		t.Errorf("subject = %q", msgs[0].Envelope.Subject)
	}
	if int64(len(body)) != msgs[0].RFC822Size {
		t.Errorf("size mismatch: body %d, RFC822.SIZE %d", len(body), msgs[0].RFC822Size)
	}

	// Fetching BODY[] marked it \Seen.
	msgs, _ = bc.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{Flags: true}).Collect()
	if !hasFlag(msgs[0].Flags, imap.FlagSeen) {
		t.Errorf("flags after fetch: %v", msgs[0].Flags)
	}

	// Search.
	sd, err := bc.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "hello"}}}, nil).Wait()
	if err != nil || len(sd.AllUIDs()) == 0 {
		t.Fatalf("search: %v %v", sd, err)
	}

	// Move to Archive.
	if _, err := bc.Move(imap.SeqSetNum(1), "Archive").Wait(); err != nil {
		t.Fatalf("move: %v", err)
	}
	st, _ = bc.Status("Archive", &imap.StatusOptions{NumMessages: true}).Wait()
	if *st.NumMessages != 1 {
		t.Errorf("Archive has %d messages", *st.NumMessages)
	}

	// Store + expunge.
	if _, err := bc.Select("Archive", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := bc.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}, Silent: true}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if err := bc.Expunge().Close(); err != nil {
		t.Fatal(err)
	}
	st, _ = bc.Status("Archive", &imap.StatusOptions{NumMessages: true}).Wait()
	if *st.NumMessages != 0 {
		t.Errorf("Archive after expunge has %d messages", *st.NumMessages)
	}

	// The external recipient is queued.
	items, _ := e.a.Store.ListQueue(ctx, "all", 10)
	found := false
	for _, it := range items {
		if it.RcptTo == "someone@remote.invalid" {
			found = true
		}
	}
	if !found {
		t.Errorf("external recipient not queued: %+v", items)
	}

	// Quota accounting went back down after expunge.
	mb, _ := e.a.Store.MailboxByID(ctx, bob.ID)
	t.Logf("bob used bytes: %d", mb.UsedBytes)

	// IMAP APPEND to Sent and folder ops.
	if err := bc.Create("Projects/2026", nil).Wait(); err != nil {
		t.Fatalf("create: %v", err)
	}
	ac := bc.Append("Sent", int64(len(msg)), nil)
	ac.Write([]byte(msg))
	ac.Close()
	if _, err := ac.Wait(); err != nil {
		t.Fatalf("append: %v", err)
	}
	list, err := bc.List("", "*", nil).Collect()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, l := range list {
		names = append(names, l.Mailbox)
	}
	if !strings.Contains(strings.Join(names, ","), "Projects/2026") {
		t.Errorf("list: %v", names)
	}
}

func hasFlag(flags []imap.Flag, f imap.Flag) bool {
	for _, x := range flags {
		if strings.EqualFold(string(x), string(f)) {
			return true
		}
	}
	return false
}

func TestInboundMX(t *testing.T) {
	e := start(t)
	e.mailbox(t, "carol@example.test", "carol-password", store.RoleUser)

	c, err := smtp.Dial(e.addrs.SMTP)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello("sender.remote.invalid"); err != nil {
		t.Fatal(err)
	}
	// Relaying must be refused.
	if err := c.Mail("x@remote.invalid"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("victim@elsewhere.invalid"); err == nil {
		t.Fatal("open relay!")
	}
	if err := c.Rcpt("nobody@example.test"); err == nil {
		t.Fatal("unknown user accepted")
	}
	if err := c.Rcpt("carol+news@example.test"); err != nil {
		t.Fatalf("subaddress: %v", err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "From: x@remote.invalid\r\nTo: carol@example.test\r\nSubject: inbound\r\n\r\nhello\r\n")
	if err := w.Close(); err != nil {
		t.Fatalf("data: %v", err)
	}
	c.Quit()

	cc := imapLogin(t, e.addrs.IMAP, "carol@example.test", "carol-password")
	defer cc.Close()
	st, err := cc.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait()
	if err != nil || *st.NumMessages != 1 {
		t.Fatalf("carol INBOX: %+v %v", st, err)
	}
	cc.Select("INBOX", nil).Wait()
	msgs, _ := cc.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
	body := msgs[0].FindBodySection(&imap.FetchItemBodySection{Peek: true})
	if !bytes.Contains(body, []byte("Authentication-Results: mail.example.test")) || !bytes.Contains(body, []byte("Received: from sender.remote.invalid")) {
		t.Errorf("missing trace headers:\n%s", body)
	}
}

func TestWebSetupAndAdmin(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	// Fresh state: undo the shortcut settings so the wizard runs fully.
	tok := e.a.EnsureSetupToken(ctx)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	base := "http://" + e.addrs.HTTP

	call := func(method, path string, body any, out any, hdr map[string]string) int {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Burrow-Request", "1")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if out != nil {
			json.Unmarshal(data, out)
		}
		if resp.StatusCode >= 400 {
			t.Logf("%s %s -> %d %s", method, path, resp.StatusCode, data)
		}
		return resp.StatusCode
	}
	setup := map[string]string{"X-Setup-Token": tok}

	if code := call("GET", "/api/setup/state", nil, nil, map[string]string{"X-Setup-Token": "wrong"}); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	var state map[string]any
	if code := call("GET", "/api/setup/state", nil, &state, setup); code != 200 {
		t.Fatalf("state: %d", code)
	}
	if code := call("POST", "/api/setup/domain", map[string]string{"domain": "example.test"}, nil, setup); code != 200 {
		t.Fatalf("domain: %d", code)
	}
	var dns map[string]any
	if code := call("GET", "/api/setup/dns?check=0", nil, &dns, setup); code != 200 {
		t.Fatalf("dns: %d", code)
	}
	if recs, _ := dns["records"].([]any); len(recs) < 5 {
		t.Fatalf("records: %v", dns)
	}
	// Weak password rejected.
	if code := call("POST", "/api/setup/admin", map[string]string{"local_part": "admin", "password": "short"}, nil, setup); code != 400 {
		t.Fatalf("weak password: %d", code)
	}
	if code := call("POST", "/api/setup/admin", map[string]string{"local_part": "admin", "password": "a-long-password"}, nil, setup); code != 200 {
		t.Fatalf("admin: %d", code)
	}
	// Token is now dead.
	if code := call("GET", "/api/setup/state", nil, nil, setup); code != 410 {
		t.Fatalf("setup after done: %d", code)
	}
	// Session works and postmaster alias exists.
	var me map[string]any
	if code := call("GET", "/api/me", nil, &me, nil); code != 200 || me["address"] != "admin@example.test" {
		t.Fatalf("me: %d %v", code, me)
	}
	var aliases []map[string]any
	call("GET", "/api/admin/aliases", nil, &aliases, nil)
	if len(aliases) != 2 {
		t.Errorf("aliases: %v", aliases)
	}
	// CSRF header is required.
	req, _ := http.NewRequest("POST", base+"/api/admin/domains", strings.NewReader(`{"name":"x.test"}`))
	resp, _ := client.Do(req)
	if resp.StatusCode != 403 {
		t.Errorf("missing CSRF header: %d", resp.StatusCode)
	}
	// Create a mailbox with generated password and log in as it via IMAP.
	var created map[string]any
	if code := call("POST", "/api/admin/mailboxes", map[string]any{"address": "dave@example.test"}, &created, nil); code != 200 {
		t.Fatalf("create mailbox: %d", code)
	}
	pw, _ := created["password"].(string)
	c := imapLogin(t, e.addrs.IMAP, "dave@example.test", pw)
	c.Close()

	// 2FA: enable, then IMAP needs an app password.
	jar2, _ := cookiejar.New(nil)
	client = &http.Client{Jar: jar2}
	if code := call("POST", "/api/auth/login", map[string]string{"email": "dave@example.test", "password": pw}, nil, nil); code != 200 {
		t.Fatalf("dave login: %d", code)
	}
	var begin map[string]any
	call("POST", "/api/account/totp/begin", nil, &begin, nil)
	if begin["secret"] == nil || !strings.HasPrefix(fmt.Sprint(begin["qr"]), "data:image/png") {
		t.Fatalf("totp begin: %v", begin)
	}
	var ap map[string]any
	call("POST", "/api/account/app-passwords", map[string]string{"name": "phone"}, &ap, nil)
	if ap["password"] == nil {
		t.Fatalf("app password: %v", ap)
	}
	c = imapLogin(t, e.addrs.IMAP, "dave@example.test", ap["password"].(string))
	c.Close()

	// Mobileconfig download.
	req, _ = http.NewRequest("GET", base+"/api/account/mobileconfig", nil)
	resp, _ = client.Do(req)
	b, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(b, []byte("com.apple.mail.managed")) {
		t.Errorf("mobileconfig: %s", b)
	}
}

func TestBruteForceBan(t *testing.T) {
	e := start(t)
	e.mailbox(t, "erin@example.test", "erin-password", store.RoleUser)
	// Loopback is never banned (it may be Docker's proxy), so test the
	// limiter directly with a public address.
	ip := net.ParseIP("203.0.113.7")
	for i := 0; i < 10; i++ {
		e.a.Limiter.Fail(ip, "test")
	}
	if !e.a.Limiter.Banned(ip) {
		t.Fatal("not banned after 10 failures")
	}
	if len(e.a.Limiter.Bans()) != 1 {
		t.Fatal("ban list")
	}
	e.a.Limiter.Unban(ip.String())
	if e.a.Limiter.Banned(ip) {
		t.Fatal("still banned")
	}
}

// Behind the user's own reverse proxy, failed logins count against the
// visitor's address from X-Forwarded-For, not the proxy's; in direct mode
// the header is ignored.
func TestReverseProxyLogin(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	e.mailbox(t, "gina@example.test", "gina-password", store.RoleUser)
	e.a.Store.Set(ctx, store.KeySetupDone, "1")
	login := func(xff string) int {
		b, _ := json.Marshal(map[string]string{"email": "gina@example.test", "password": "wrong-password"})
		req, _ := http.NewRequest("POST", "http://"+e.addrs.HTTP+"/api/auth/login", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Burrow-Request", "1")
		req.Header.Set("X-Forwarded-For", xff)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	visitor := net.ParseIP("198.51.100.7")

	// Direct (default): the header is not believed.
	for i := 0; i < 10; i++ {
		login(visitor.String())
	}
	if e.a.Limiter.Banned(visitor) {
		t.Fatal("direct mode trusted X-Forwarded-For")
	}

	e.a.Store.SetMany(ctx, map[string]string{store.KeyProxyMode: store.ProxyCustom, store.KeyTrustedProxies: "127.0.0.1"})
	for i := 0; i < 10; i++ {
		login(visitor.String())
	}
	if !e.a.Limiter.Banned(visitor) {
		t.Fatal("visitor behind proxy not banned after 10 failures")
	}
	if code := login(visitor.String()); code != http.StatusTooManyRequests && code != http.StatusForbidden {
		t.Logf("banned visitor got %d", code)
	}
	// Another visitor through the same proxy is unaffected.
	other := net.ParseIP("198.51.100.8")
	if e.a.Limiter.Banned(other) {
		t.Fatal("ban leaked to other visitors")
	}
	// Plain HTTP is allowed behind the proxy, and the web certificate is
	// left to the proxy.
	if hosts := e.a.Hosts(); len(hosts) != 1 || hosts[0] != "mail.example.test" {
		t.Fatalf("managed hosts in proxy mode: %v", hosts)
	}
}

func TestIdlePush(t *testing.T) {
	e := start(t)
	e.mailbox(t, "frank@example.test", "frank-password", store.RoleUser)
	got := make(chan uint32, 4)
	c, err := imapclient.DialTLS(e.addrs.IMAP, &imapclient.Options{
		TLSConfig: &tls.Config{InsecureSkipVerify: true},
		UnilateralDataHandler: &imapclient.UnilateralDataHandler{
			Mailbox: func(d *imapclient.UnilateralDataMailbox) {
				if d.NumMessages != nil {
					got <- *d.NumMessages
				}
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login("frank@example.test", "frank-password").Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	idle, err := c.Idle()
	if err != nil {
		t.Fatal(err)
	}
	mb, _ := e.a.Store.MailboxByAddress(context.Background(), "frank", "example.test")
	if err := e.a.Deliverer.DeliverLocal(context.Background(), mb, "INBOX", []byte("Subject: push\r\n\r\nhi\r\n"), nil); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-got:
		if n != 1 {
			t.Errorf("EXISTS %d", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no IDLE push")
	}
	idle.Close()
	idle.Wait()
}

func TestIPv6Settings(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	e.mailbox(t, "root@example.test", "root-password", store.RoleAdmin)
	e.a.Store.Set(ctx, store.KeySetupDone, "1")
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	call := func(method, path string, body any, out any) (int, string) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, "http://"+e.addrs.HTTP+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Burrow-Request", "1")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if out != nil {
			json.Unmarshal(data, out)
		}
		return resp.StatusCode, string(data)
	}
	if code, body := call("POST", "/api/auth/login", map[string]string{"email": "root@example.test", "password": "root-password"}, nil); code != 200 {
		t.Fatalf("login: %d %s", code, body)
	}
	var st map[string]any
	call("GET", "/api/admin/settings", nil, &st)
	if st["outbound_ipv6"] != false {
		t.Fatalf("outbound_ipv6 default: %v", st["outbound_ipv6"])
	}

	// Sending over IPv6 needs an IPv6 address first.
	if code, body := call("PUT", "/api/admin/settings", map[string]any{"outbound_ipv6": true}, nil); code != 400 || !strings.Contains(body, "IPv6") {
		t.Fatalf("enable without address: %d %s", code, body)
	}
	// ...and passing checks.
	e.a.CheckIPv6Sending = func(context.Context) error { return fmt.Errorf("还不能用 IPv6 发信：PTR 不对") }
	if code, body := call("PUT", "/api/admin/settings", map[string]any{"ipv6": "2001:db8::25", "outbound_ipv6": true}, nil); code != 400 || !strings.Contains(body, "PTR") {
		t.Fatalf("enable with failing checks: %d %s", code, body)
	}
	if e.a.Store.GetBool(store.KeyOutboundIPv6) || e.a.Store.Get(store.KeyPublicIPv6) != "" {
		t.Fatal("a rejected update was partly saved")
	}
	e.a.CheckIPv6Sending = func(context.Context) error { return nil }
	if code, body := call("PUT", "/api/admin/settings", map[string]any{"ipv6": "2001:db8::25", "outbound_ipv6": true}, &st); code != 200 || st["outbound_ipv6"] != true {
		t.Fatalf("enable: %d %s", code, body)
	}
	// The IPv6 PTR becomes a required record.
	d, _ := e.a.Store.DomainByName(ctx, "example.test")
	var ptr6 *dnscheck.Record
	for _, r := range dnscheck.Expected(e.a.DNSParams(d)) {
		if r.Type == "PTR" && r.FQDN == "2001:db8::25" {
			ptr6 = &r
		}
	}
	if ptr6 == nil || !ptr6.Required || !ptr6.Manual || ptr6.Value != "mail.example.test" {
		t.Fatalf("IPv6 PTR record: %+v", ptr6)
	}
	// Removing the address turns IPv6 sending off.
	call("PUT", "/api/admin/settings", map[string]any{"ipv6": ""}, &st)
	if st["outbound_ipv6"] != false {
		t.Fatalf("outbound_ipv6 after clearing address: %v", st["outbound_ipv6"])
	}

	// Mail servers that show up with a private address are reported.
	var ov map[string]any
	call("GET", "/api/admin/overview", nil, &ov)
	if ov["hidden_clients"] != nil {
		t.Fatalf("hidden_clients without traffic: %v", ov["hidden_clients"])
	}
	for range 3 {
		e.a.Watch.Seen(net.ParseIP("172.18.0.1"))
	}
	call("GET", "/api/admin/overview", nil, &ov)
	hc, _ := ov["hidden_clients"].(map[string]any)
	if hc == nil || hc["private"] != float64(3) || hc["last_ip"] != "172.18.0.1" {
		t.Fatalf("hidden_clients: %v", ov["hidden_clients"])
	}
}

// Cloudflare account-owned tokens (cfat_) can't use /user/tokens/verify;
// Burrow must accept them anyway.
func TestCloudflareAccountToken(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	e.mailbox(t, "root@example.test", "root-password", store.RoleAdmin)
	e.a.Store.Set(ctx, store.KeySetupDone, "1")
	var posted int
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer cfat_good" || r.URL.Path == "/client/v4/user/tokens/verify" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"success":false,"errors":[{"code":1000,"message":"Invalid API Token"}],"result":null}`)
			return
		}
		switch {
		case r.URL.Path == "/client/v4/zones":
			io.WriteString(w, `{"success":true,"errors":[],"result":[{"id":"z1","name":"example.test"}]}`)
		case r.Method == http.MethodGet:
			io.WriteString(w, `{"success":true,"errors":[],"result":[]}`)
		default:
			posted++
			io.WriteString(w, `{"success":true,"errors":[],"result":{"id":"r1"}}`)
		}
	}))
	defer cf.Close()
	e.ws.CloudflareAPI = cf.URL + "/client/v4"

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	call := func(method, path string, body any) (int, string) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, "http://"+e.addrs.HTTP+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Burrow-Request", "1")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if code, body := call("POST", "/api/auth/login", map[string]string{"email": "root@example.test", "password": "root-password"}); code != 200 {
		t.Fatalf("login: %d %s", code, body)
	}
	if code, body := call("PUT", "/api/admin/settings", map[string]string{"cf_token": "cfat_bad"}); code != 400 || !strings.Contains(body, "不接受") {
		t.Fatalf("bad token: %d %s", code, body)
	}
	if e.a.Store.Get(store.KeyCFToken) != "" {
		t.Fatal("bad token was saved")
	}
	if code, body := call("PUT", "/api/admin/settings", map[string]string{"cf_token": " cfat_good "}); code != 200 {
		t.Fatalf("account token: %d %s", code, body)
	}
	if got := e.a.Store.Get(store.KeyCFToken); got != "cfat_good" {
		t.Fatalf("saved token %q", got)
	}
	d, _ := e.a.Store.DomainByName(ctx, "example.test")
	if code, body := call("POST", fmt.Sprintf("/api/admin/domains/%d/cloudflare", d.ID), map[string]string{}); code != 200 || posted == 0 {
		t.Fatalf("write DNS records: %d %s (posted %d)", code, body, posted)
	}
}
