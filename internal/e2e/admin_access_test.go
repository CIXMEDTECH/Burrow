package e2e

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"burrow/internal/store"
)

type meResp struct {
	Address       string `json:"address"`
	IsAdmin       bool   `json:"is_admin"`
	Impersonation *struct {
		Actor     string `json:"actor"`
		ExpiresAt int64  `json:"expires_at"`
	} `json:"impersonation"`
}

func TestAdminEntersMailbox(t *testing.T) {
	e := start(t)
	admin := e.mailbox(t, "alice@example.test", "alice-password-1", store.RoleAdmin)
	bobMB := e.mailbox(t, "bob@example.test", "bob-password-12", store.RoleUser)
	alice := e.login(t, "alice@example.test", "alice-password-1")
	bob := e.login(t, "bob@example.test", "bob-password-12")

	// Mail for Bob, unread.
	bob.post("/api/mail/send", map[string]any{"to": []string{"bob@example.test"}, "subject": "私人信件", "text": "内容"}, nil)

	// A regular user cannot enter anyone's mailbox.
	if code, _ := bob.do("POST", "/api/admin/mailboxes/"+itoa(admin.ID)+"/enter", map[string]any{}, nil); code != http.StatusForbidden {
		t.Fatalf("user enter: %d", code)
	}
	// Nor can an admin enter their own.
	if code, _ := alice.do("POST", "/api/admin/mailboxes/"+itoa(admin.ID)+"/enter", map[string]any{}, nil); code != http.StatusBadRequest {
		t.Fatalf("enter own: %d", code)
	}

	alice.post("/api/admin/mailboxes/"+itoa(bobMB.ID)+"/enter", map[string]any{"reason": "离职交接"}, nil)
	var me meResp
	alice.get("/api/me", &me)
	if me.Address != "bob@example.test" || me.IsAdmin || me.Impersonation == nil || me.Impersonation.Actor != "alice@example.test" {
		t.Fatalf("me while inside: %+v", me)
	}

	// Reading leaves the message unread for Bob.
	var inbox msgList
	alice.get("/api/mail/messages?folder=INBOX", &inbox)
	if len(inbox.Messages) != 1 {
		t.Fatalf("inbox: %+v", inbox)
	}
	var m msgDetail
	alice.get("/api/mail/message?folder=INBOX&uid="+itoa(int64(inbox.Messages[0].UID)), &m)
	alice.get("/api/mail/messages?folder=INBOX", &inbox)
	if inbox.Messages[0].Seen {
		t.Error("admin reading marked the message seen")
	}

	// The admin console and Bob's account settings are closed while inside.
	if code, _ := alice.do("GET", "/api/admin/mailboxes", nil, nil); code != http.StatusForbidden {
		t.Errorf("admin API while inside: %d", code)
	}
	if code, _ := alice.do("POST", "/api/account/password", map[string]string{"current": "x", "new": "y"}, nil); code != http.StatusForbidden {
		t.Errorf("account API while inside: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/mail/prefs", map[string]string{"signature": "x"}, nil); code != http.StatusForbidden {
		t.Errorf("prefs while inside: %d", code)
	}

	// Sending works, as Bob, and is recorded.
	alice.post("/api/mail/send", map[string]any{"to": []string{"bob@example.test"}, "subject": "代发", "text": "hi"}, nil)

	// Back to the admin console.
	var leave map[string]any
	alice.post("/api/auth/leave", map[string]any{}, &leave)
	if leave["restored"] != true {
		t.Fatalf("leave: %v", leave)
	}
	alice.get("/api/me", &me)
	if me.Address != "alice@example.test" || !me.IsAdmin || me.Impersonation != nil {
		t.Fatalf("me after leaving: %+v", me)
	}

	var log []store.AuditEntry
	alice.get("/api/admin/audit?mailbox="+itoa(bobMB.ID), &log)
	var actions []string
	for i := len(log) - 1; i >= 0; i-- {
		actions = append(actions, log[i].Action)
		if log[i].Actor != "alice@example.test" || log[i].Target != "bob@example.test" || log[i].Visit == "" {
			t.Errorf("entry: %+v", log[i])
		}
	}
	if got := strings.Join(actions, ","); got != "enter,read,send,leave" {
		t.Errorf("audit actions: %s", got)
	}
	if !strings.Contains(log[len(log)-1].Detail, "离职交接") {
		t.Errorf("enter detail: %q", log[len(log)-1].Detail)
	}

	// Bob sees the visit on his account page, unless admins hide it.
	var mine struct {
		Shown  bool `json:"shown"`
		Visits []struct {
			Actor string `json:"actor"`
		} `json:"visits"`
	}
	bob.get("/api/account/admin-access", &mine)
	if !mine.Shown || len(mine.Visits) != 1 || mine.Visits[0].Actor != "alice@example.test" {
		t.Errorf("bob's view: %+v", mine)
	}
	e.a.Store.Set(t.Context(), store.KeyHideAdminAccess, "1")
	bob.get("/api/account/admin-access", &mine)
	if mine.Shown || len(mine.Visits) != 0 {
		t.Errorf("hidden view: %+v", mine)
	}

	// A disabled mailbox can still be opened by an admin; the visit ends
	// when the admin stops being one.
	bobMB.Active = false
	e.a.Store.UpdateMailbox(t.Context(), bobMB)
	alice.post("/api/admin/mailboxes/"+itoa(bobMB.ID)+"/enter", map[string]any{}, nil)
	alice.get("/api/me", &me)
	if me.Address != "bob@example.test" {
		t.Fatalf("enter disabled: %+v", me)
	}
	// When the visit runs out, the admin's own session comes back.
	if _, err := e.a.DB.Exec(t.Context(), "UPDATE web_sessions SET expires_at = 1 WHERE actor_id <> 0"); err != nil {
		t.Fatal(err)
	}
	if code, _ := alice.do("GET", "/api/mail/folders", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("mail API after the visit ran out: %d", code)
	}
	alice.get("/api/me", &me)
	if me.Address != "alice@example.test" || !me.IsAdmin {
		t.Fatalf("after expiry: %+v", me)
	}
	// Logging out ends both sessions.
	alice.post("/api/admin/mailboxes/"+itoa(bobMB.ID)+"/enter", map[string]any{}, nil)
	alice.post("/api/auth/logout", map[string]any{}, nil)
	if code, _ := alice.do("GET", "/api/me", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("after logout: %d", code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestMarkdownMail(t *testing.T) {
	e := start(t)
	e.mailbox(t, "alice@example.test", "alice-password-1", store.RoleUser)
	alice := e.login(t, "alice@example.test", "alice-password-1")

	// Preferences: Markdown by default, then a signature.
	var prefs store.MailPrefs
	alice.get("/api/mail/prefs", &prefs)
	if prefs.Format != store.FormatMarkdown || prefs.Signature != "" {
		t.Fatalf("default prefs: %+v", prefs)
	}
	if code, data := alice.do("PUT", "/api/mail/prefs", map[string]string{"signature": "小红\r\n产品部\n\n", "format": "plain"}, &prefs); code != 200 {
		t.Fatalf("set prefs: %d %s", code, data)
	}
	alice.get("/api/mail/prefs", &prefs)
	if prefs.Format != store.FormatPlain || prefs.Signature != "小红\n产品部" {
		t.Fatalf("saved prefs: %+v", prefs)
	}

	var pv struct {
		HTML string `json:"html"`
	}
	alice.post("/api/mail/preview", map[string]string{"text": "**你好**"}, &pv)
	if !strings.Contains(pv.HTML, "<strong>你好</strong>") {
		t.Fatalf("preview: %s", pv.HTML)
	}

	// Markdown goes out as text + HTML; the draft remembers the format.
	alice.post("/api/mail/send", map[string]any{"to": []string{"alice@example.test"}, "subject": "md", "text": "# 标题\n\n- 一\n- 二", "format": "markdown"}, nil)
	var inbox msgList
	alice.get("/api/mail/messages?folder=INBOX", &inbox)
	var m struct {
		msgDetail
		Format string `json:"compose_format"`
	}
	alice.get("/api/mail/message?folder=INBOX&uid="+itoa(int64(inbox.Messages[0].UID)), &m)
	if !m.HasHTML || !strings.Contains(m.Text, "# 标题") {
		t.Fatalf("received: html=%v text=%q", m.HasHTML, m.Text)
	}
	html := alice.get("/api/mail/message/html?folder=INBOX&uid="+itoa(int64(inbox.Messages[0].UID)), nil)
	if !strings.Contains(string(html), "<h1") || !strings.Contains(string(html), "<li") {
		t.Fatalf("html part: %s", html)
	}

	var saved struct {
		UID    uint32 `json:"uid"`
		Folder string `json:"folder"`
	}
	alice.post("/api/mail/drafts", map[string]any{"subject": "草稿", "text": "*斜体*", "format": "markdown"}, &saved)
	alice.get("/api/mail/message?folder="+saved.Folder+"&uid="+itoa(int64(saved.UID)), &m)
	if m.Format != "markdown" || strings.TrimSpace(m.Text) != "*斜体*" {
		t.Fatalf("draft: format=%q text=%q", m.Format, m.Text)
	}

	// Address suggestions come from mail the user sent and received,
	// without the user's own addresses.
	e.mailbox(t, "carol@example.test", "carol-password-1", store.RoleUser)
	var contacts []struct{ Name, Address string }
	alice.post("/api/mail/send", map[string]any{"to": []string{"Carol <carol@example.test>"}, "subject": "hi", "text": "x"}, nil)
	alice.get("/api/mail/contacts", &contacts)
	if len(contacts) != 1 || contacts[0].Address != "carol@example.test" || contacts[0].Name != "Carol" {
		t.Fatalf("contacts: %+v", contacts)
	}
}
