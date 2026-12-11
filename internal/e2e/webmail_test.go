package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/store"
)

// webClient is a signed-in browser session.
type webClient struct {
	t    *testing.T
	c    *http.Client
	base string
}

func (e *env) login(t *testing.T, addr, pw string) *webClient {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	wc := &webClient{t: t, c: &http.Client{Jar: jar}, base: "http://" + e.addrs.HTTP}
	if code, body := wc.do("POST", "/api/auth/login", map[string]string{"email": addr, "password": pw}, nil); code != 200 {
		t.Fatalf("login %s: %d %s", addr, code, body)
	}
	return wc
}

func (wc *webClient) do(method, path string, body any, out any) (int, []byte) {
	wc.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, wc.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Burrow-Request", "1")
	resp, err := wc.c.Do(req)
	if err != nil {
		wc.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil && resp.StatusCode < 300 {
			wc.t.Fatalf("%s %s: %v\n%s", method, path, err, data)
		}
	}
	return resp.StatusCode, data
}

func (wc *webClient) get(path string, out any) []byte {
	wc.t.Helper()
	code, data := wc.do("GET", path, nil, out)
	if code != 200 {
		wc.t.Fatalf("GET %s: %d %s", path, code, data)
	}
	return data
}

func (wc *webClient) post(path string, body any, out any) {
	wc.t.Helper()
	code, data := wc.do("POST", path, body, out)
	if code != 200 {
		wc.t.Fatalf("POST %s: %d %s", path, code, data)
	}
}

func (wc *webClient) upload(name, content string) string {
	wc.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	io.WriteString(fw, content)
	mw.Close()
	req, _ := http.NewRequest("POST", wc.base+"/api/mail/uploads", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Burrow-Request", "1")
	resp, err := wc.c.Do(req)
	if err != nil {
		wc.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	data, _ := io.ReadAll(resp.Body)
	json.Unmarshal(data, &out)
	if resp.StatusCode != 200 || out.ID == "" {
		wc.t.Fatalf("upload: %d %s", resp.StatusCode, data)
	}
	return out.ID
}

type folderList struct {
	Folders []struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		Total  int    `json:"total"`
		Unread int    `json:"unread"`
	} `json:"folders"`
}

func (f folderList) count(name string) (total, unread int) {
	for _, x := range f.Folders {
		if x.Name == name {
			return x.Total, x.Unread
		}
	}
	return -1, -1
}

type msgList struct {
	Total    int `json:"total"`
	Messages []struct {
		UID         uint32 `json:"uid"`
		Subject     string `json:"subject"`
		Seen        bool   `json:"seen"`
		Answered    bool   `json:"answered"`
		Attachments bool   `json:"attachments"`
		Snippet     string `json:"snippet"`
		From        *struct {
			Name, Address string
		} `json:"from"`
	} `json:"messages"`
}

type msgDetail struct {
	UID         uint32   `json:"uid"`
	Subject     string   `json:"subject"`
	Text        string   `json:"text"`
	HasHTML     bool     `json:"has_html"`
	Remote      bool     `json:"remote_content"`
	MessageID   string   `json:"message_id"`
	InReplyTo   []string `json:"in_reply_to"`
	Seen        bool     `json:"seen"`
	Bcc         []struct{ Address string }
	Attachments []struct {
		Part     string `json:"part"`
		Filename string `json:"filename"`
		Size     int    `json:"size"`
		Inline   bool   `json:"inline"`
	} `json:"attachments"`
}

func TestWebmail(t *testing.T) {
	e := start(t)
	e.mailbox(t, "alice@example.test", "alice-password-1", store.RoleAdmin)
	bobMB := e.mailbox(t, "bob@example.test", "bob-password-12", store.RoleUser)
	bobMB.DisplayName = "鲍勃"
	e.a.Store.UpdateMailbox(t.Context(), bobMB)
	alice := e.login(t, "alice@example.test", "alice-password-1")
	bob := e.login(t, "bob@example.test", "bob-password-12")

	// A new mailbox has the standard folders, all empty.
	var fl folderList
	bob.get("/api/mail/folders", &fl)
	var roles []string
	for _, f := range fl.Folders {
		roles = append(roles, f.Role)
	}
	if got := strings.Join(roles, ","); got != "inbox,drafts,sent,archive,junk,trash" {
		t.Fatalf("folders: %s", got)
	}

	// Alice writes to Bob (local), Carol (remote) and Bcc Dave (remote),
	// with an attachment.
	up := alice.upload("报告.txt", "季度数字\n")
	var sendResp map[string]any
	alice.post("/api/mail/send", map[string]any{
		"to": []string{"鲍勃 <bob@example.test>, carol@remote.test"}, "bcc": []string{"dave@remote.test"},
		"subject": "你好 Bob", "text": "第一行\n第二行",
		"attachments": []map[string]any{{"upload": up}},
	}, &sendResp)
	if sendResp["warning"] != "" {
		t.Errorf("warning: %v", sendResp["warning"])
	}
	queued, _ := e.a.Store.ListQueue(t.Context(), "all", 10)
	var rcpts []string
	for _, q := range queued {
		rcpts = append(rcpts, q.RcptTo)
	}
	if got := strings.Join(rcpts, ","); !strings.Contains(got, "carol@remote.test") || !strings.Contains(got, "dave@remote.test") || strings.Contains(got, "bob@") {
		t.Errorf("queue: %s", got)
	}

	// Bob's inbox has it, unread, with a snippet and an attachment.
	var inbox msgList
	bob.get("/api/mail/messages?folder=INBOX", &inbox)
	if inbox.Total != 1 || inbox.Messages[0].Subject != "你好 Bob" || inbox.Messages[0].Seen || !inbox.Messages[0].Attachments {
		t.Fatalf("bob inbox: %+v", inbox)
	}
	if inbox.Messages[0].Snippet != "第一行 第二行" {
		t.Errorf("snippet: %q", inbox.Messages[0].Snippet)
	}
	uid := inbox.Messages[0].UID

	// Bob has an IMAP session open; reading in the web marks it seen there too.
	ic := imapLogin(t, e.addrs.IMAP, "bob@example.test", "bob-password-12")
	defer ic.Close()
	if _, err := ic.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	var detail msgDetail
	bob.get(fmt.Sprintf("/api/mail/message?folder=INBOX&uid=%d", uid), &detail)
	if !strings.Contains(detail.Text, "第二行") || len(detail.Attachments) != 1 || detail.Attachments[0].Filename != "报告.txt" || len(detail.Bcc) != 0 {
		t.Fatalf("detail: %+v", detail)
	}
	part := bob.get(fmt.Sprintf("/api/mail/message/part?folder=INBOX&uid=%d&part=%s", uid, detail.Attachments[0].Part), nil)
	if string(part) != "季度数字\n" {
		t.Errorf("attachment: %q", part)
	}
	msgs, err := ic.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{Flags: true}).Collect()
	if err != nil || len(msgs) != 1 || !hasFlag(msgs[0].Flags, imap.FlagSeen) {
		t.Errorf("IMAP flags after web read: %v %v", msgs, err)
	}

	// Alice's Sent copy keeps the Bcc.
	var sent msgList
	alice.get("/api/mail/messages?folder=Sent", &sent)
	if sent.Total != 1 {
		t.Fatalf("sent: %+v", sent)
	}
	var sentDetail msgDetail
	alice.get(fmt.Sprintf("/api/mail/message?folder=Sent&uid=%d", sent.Messages[0].UID), &sentDetail)
	if len(sentDetail.Bcc) != 1 || sentDetail.Bcc[0].Address != "dave@remote.test" {
		t.Errorf("sent bcc: %+v", sentDetail.Bcc)
	}

	// Bob replies; the thread headers point at Alice's message and the
	// original is marked answered.
	bob.post("/api/mail/send", map[string]any{
		"to": []string{"alice@example.test"}, "subject": "Re: 你好 Bob", "text": "收到\n\n> 第一行",
		"reply_to": map[string]any{"folder": "INBOX", "uid": uid},
	}, nil)
	// (Alice also has bounces for the remote test domain.)
	var aliceInbox msgList
	alice.get("/api/mail/messages?folder=INBOX&q=re:", &aliceInbox)
	if aliceInbox.Total != 1 || aliceInbox.Messages[0].From.Name != "鲍勃" {
		t.Fatalf("alice inbox: %+v", aliceInbox)
	}
	var reply msgDetail
	alice.get(fmt.Sprintf("/api/mail/message?folder=INBOX&uid=%d&peek=1", aliceInbox.Messages[0].UID), &reply)
	if len(reply.InReplyTo) != 1 || reply.InReplyTo[0] != detail.MessageID || reply.Seen {
		t.Errorf("reply threading: %+v (want %s)", reply.InReplyTo, detail.MessageID)
	}
	bob.get("/api/mail/messages?folder=INBOX", &inbox)
	if !inbox.Messages[0].Answered {
		t.Errorf("original not marked answered")
	}

	// Forward with the original attachment, saved as a draft first.
	var draft struct {
		UID         uint32 `json:"uid"`
		Attachments []struct {
			Part string `json:"part"`
		} `json:"attachments"`
	}
	bob.post("/api/mail/drafts", map[string]any{
		"to": []string{"alice@example.test"}, "subject": "Fwd: 你好 Bob", "text": "看看这个",
		"attachments": []map[string]any{{"folder": "INBOX", "uid": uid, "part": detail.Attachments[0].Part}},
	}, &draft)
	if draft.UID == 0 || len(draft.Attachments) != 1 {
		t.Fatalf("draft: %+v", draft)
	}
	var drafts msgList
	bob.get("/api/mail/messages?folder=Drafts", &drafts)
	if drafts.Total != 1 {
		t.Fatalf("drafts: %+v", drafts)
	}
	bob.post("/api/mail/send", map[string]any{
		"to": []string{"alice@example.test"}, "subject": "Fwd: 你好 Bob", "text": "看看这个",
		"attachments": []map[string]any{{"folder": "Drafts", "uid": draft.UID, "part": draft.Attachments[0].Part}},
		"forward":     map[string]any{"folder": "INBOX", "uid": uid}, "draft_uid": draft.UID,
	}, nil)
	bob.get("/api/mail/messages?folder=Drafts", &drafts)
	if drafts.Total != 0 {
		t.Errorf("draft not removed after sending: %+v", drafts)
	}
	alice.get("/api/mail/messages?folder=INBOX&q=fwd", &aliceInbox)
	if aliceInbox.Total != 1 || !aliceInbox.Messages[0].Attachments {
		t.Errorf("forward search: %+v", aliceInbox)
	}

	// Unknown local recipient: nothing is sent.
	code, body := bob.do("POST", "/api/mail/send", map[string]any{"to": []string{"nobody@example.test", "alice@example.test"}, "subject": "x", "text": "x"}, nil)
	if code != 400 || !strings.Contains(string(body), "nobody@example.test") {
		t.Errorf("unknown recipient: %d %s", code, body)
	}
	// Sending as someone else is refused.
	code, _ = bob.do("POST", "/api/mail/send", map[string]any{"from": "alice@example.test", "to": []string{"alice@example.test"}, "text": "x"}, nil)
	if code != 400 {
		t.Errorf("foreign From: %d", code)
	}

	// Delete moves to Trash; deleting there removes it for good.
	bob.post("/api/mail/messages/delete", map[string]any{"folder": "INBOX", "uids": []uint32{uid}}, nil)
	bob.get("/api/mail/folders", &fl)
	if total, _ := fl.count("Trash"); total != 1 {
		t.Fatalf("trash after delete: %+v", fl)
	}
	var trash msgList
	bob.get("/api/mail/messages?folder=Trash", &trash)
	var del map[string]any
	bob.post("/api/mail/messages/delete", map[string]any{"folder": "Trash", "uids": []uint32{trash.Messages[0].UID}}, &del)
	if del["permanent"] != true {
		t.Errorf("delete in trash: %v", del)
	}
	bob.get("/api/mail/folders", &fl)
	if total, _ := fl.count("Trash"); total != 0 {
		t.Errorf("trash not empty: %+v", fl)
	}

	// Folders: create, move into, rename, delete. System folders are protected.
	bob.post("/api/mail/folders", map[string]any{"name": "项目"}, nil)
	bob.get("/api/mail/messages?folder=Sent", &sent)
	bob.post("/api/mail/messages/move", map[string]any{"folder": "Sent", "uids": []uint32{sent.Messages[0].UID}, "to": "项目"}, nil)
	bob.post("/api/mail/folders/rename", map[string]any{"name": "项目", "new_name": "项目/2026"}, nil)
	bob.get("/api/mail/folders", &fl)
	if total, _ := fl.count("项目/2026"); total != 1 {
		t.Errorf("renamed folder: %+v", fl)
	}
	if code, _ := bob.do("POST", "/api/mail/folders/delete", map[string]any{"name": "Sent"}, nil); code != 400 {
		t.Errorf("delete Sent: %d", code)
	}
	bob.post("/api/mail/folders/delete", map[string]any{"name": "项目"}, nil)
	bob.get("/api/mail/folders", &fl)
	if len(fl.Folders) != 6 {
		t.Errorf("folders after delete: %+v", fl)
	}

	// Another user's message is not reachable.
	if code, _ := alice.do("GET", fmt.Sprintf("/api/mail/message?folder=Trash&uid=%d", uid), nil, nil); code != 404 {
		t.Errorf("other user's folder: %d", code)
	}
}

func TestWebmailHTML(t *testing.T) {
	e := start(t)
	e.mailbox(t, "erin@example.test", "erin-password-1", store.RoleUser)
	raw := "From: Shop <news@shop.test>\r\nTo: erin@example.test\r\nSubject: =?GBK?B?1tDOxA==?=\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=b1\r\n\r\n" +
		"--b1\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		"<html><head><meta http-equiv=\"refresh\" content=\"0;url=https://evil.test\"><script>alert(1)</script></head>" +
		"<body onload=\"x()\"><p>Hello <b>Erin</b></p><img src=\"cid:logo@shop\"><img src=\"https://track.test/p.gif\"></body></html>\r\n" +
		"--b1\r\nContent-Type: image/png\r\nContent-ID: <logo@shop>\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n" +
		"--b1--\r\n"
	if err := e.a.Deliverer.DeliverLocal(t.Context(), mustMailbox(t, e, "erin@example.test"), "INBOX", []byte(raw), nil); err != nil {
		t.Fatal(err)
	}
	erin := e.login(t, "erin@example.test", "erin-password-1")
	var list msgList
	erin.get("/api/mail/messages", &list)
	if list.Total != 1 || list.Messages[0].Subject != "中文" || list.Messages[0].Snippet != "Hello Erin" || list.Messages[0].Attachments {
		t.Fatalf("list: %+v", list)
	}
	var d msgDetail
	erin.get(fmt.Sprintf("/api/mail/message?uid=%d", list.Messages[0].UID), &d)
	if !d.HasHTML || !d.Remote || len(d.Attachments) != 1 || !d.Attachments[0].Inline {
		t.Fatalf("detail: %+v", d)
	}
	req, _ := http.NewRequest("GET", erin.base+fmt.Sprintf("/api/mail/message/html?uid=%d", d.UID), nil)
	resp, err := erin.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "img-src data:;") || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("csp: %s / %s", csp, resp.Header.Get("X-Frame-Options"))
	}
	html := string(body)
	for _, bad := range []string{"<script", "alert(1)", "refresh", "onload", "cid:"} {
		if strings.Contains(html, bad) {
			t.Errorf("html still has %q:\n%s", bad, html)
		}
	}
	if !strings.Contains(html, `src="data:image/png;base64,iVBORw0KGgo="`) || !strings.Contains(html, "https://track.test/p.gif") {
		t.Errorf("html images:\n%s", html)
	}
}

func mustMailbox(t *testing.T, e *env, addr string) *store.Mailbox {
	local, domain, _ := strings.Cut(addr, "@")
	mb, err := e.a.Store.MailboxByAddress(t.Context(), local, domain)
	if err != nil {
		t.Fatal(err)
	}
	return mb
}

func TestPhoneSetup(t *testing.T) {
	e := start(t)
	ctx := t.Context()
	e.mailbox(t, "fay@example.test", "fay-password-12", store.RoleUser)
	if _, err := e.a.AddDomain(ctx, "other.test"); err != nil {
		t.Fatal(err)
	}
	fay := e.login(t, "fay@example.test", "fay-password-12")

	// The profile keeps its identifier, so installing it again replaces
	// the account instead of adding a second one.
	p1 := string(fay.get("/api/account/mobileconfig", nil))
	p2 := string(fay.get("/api/account/mobileconfig", nil))
	id := func(p string) string {
		i := strings.LastIndex(p, "<key>PayloadIdentifier</key><string>")
		return p[i : i+90]
	}
	if id(p1) != id(p2) || !strings.Contains(p1, "<string>mail.example.test</string>") || !strings.Contains(p1, "<integer>993</integer>") || !strings.Contains(p1, "<integer>465</integer>") {
		t.Errorf("profile:\n%s", p1)
	}

	// QR link: works without a session, for a limited time only.
	var link struct {
		URL string `json:"url"`
		QR  string `json:"qr"`
	}
	fay.post("/api/account/mobileconfig/link", nil, &link)
	if !strings.HasPrefix(link.QR, "data:image/png;base64,") || !strings.Contains(link.URL, "/mobileconfig/") {
		t.Fatalf("link: %+v", link)
	}
	resp, err := http.Get(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-apple-aspen-config" || !strings.Contains(string(body), "fay@example.test") {
		t.Errorf("profile by link: %d %s", resp.StatusCode, body)
	}
	resp, _ = http.Get(link.URL[:len(link.URL)-3] + "xyz")
	resp.Body.Close()
	if resp.StatusCode != 410 {
		t.Errorf("tampered link: %d", resp.StatusCode)
	}

	// Autoconfig answers for the domain of the address asked about.
	resp, _ = http.Get(fay.base + "/.well-known/autoconfig/mail/config-v1.1.xml?emailaddress=x@other.test")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "<domain>other.test</domain>") || !strings.Contains(string(body), "<hostname>mail.example.test</hostname>") || !strings.Contains(string(body), "<port>587</port>") {
		t.Errorf("autoconfig:\n%s", body)
	}

	// Old host names from a previous server: certificates and DNS records.
	admin := e.mailbox(t, "root@example.test", "root-password-1", store.RoleAdmin)
	_ = admin
	root := e.login(t, "root@example.test", "root-password-1")
	code, data := root.do("PUT", "/api/admin/settings", map[string]any{"mail_host_aliases": "imap.example.test， SMTP.example.test, mail.example.test"}, nil)
	if code != 200 {
		t.Fatalf("save aliases: %d %s", code, data)
	}
	hosts := strings.Join(e.a.Hosts(), ",")
	if hosts != "mail.example.test,mailbox.example.test,imap.example.test,smtp.example.test" {
		t.Errorf("cert hosts: %s", hosts)
	}
	if code, _ := root.do("PUT", "/api/admin/settings", map[string]any{"mail_host_aliases": "mailbox.example.test"}, nil); code != 400 {
		t.Errorf("web host as alias: %d", code)
	}
}
