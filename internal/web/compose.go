package web

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/store"
	"burrow/internal/webmail"
)

// Writing mail: Markdown preview, the user's signature and default
// format, and address suggestions from recent mail.

// composeFormatOf reads the format a draft was written in.
func composeFormatOf(raw []byte) string {
	h := webmail.HeaderOf(raw)
	switch strings.ToLower(strings.TrimSpace(h.Get(webmail.ComposeHeader))) {
	case store.FormatMarkdown:
		return store.FormatMarkdown
	case store.FormatPlain:
		return store.FormatPlain
	}
	return ""
}

func (s *Server) handleMailPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"html": webmail.MarkdownToHTML(in.Text)})
}

func (s *Server) handleMailPrefs(w http.ResponseWriter, r *http.Request) {
	p, err := s.App.Store.MailPrefs(r.Context(), userFrom(r).ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) handleMailPrefsUpdate(w http.ResponseWriter, r *http.Request) {
	var in store.MailPrefs
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	in.Signature = strings.TrimRight(strings.ReplaceAll(in.Signature, "\r\n", "\n"), "\n ")
	if utf8.RuneCountInString(in.Signature) > 2000 {
		writeError(w, http.StatusBadRequest, "签名太长，最多 2000 个字")
		return
	}
	if in.Format != store.FormatPlain {
		in.Format = store.FormatMarkdown
	}
	if err := s.App.Store.SetMailPrefs(r.Context(), userFrom(r).ID, &in); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, in)
}

type contact struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	score   int
	last    int64
}

type contactCache struct {
	at   time.Time
	list []contact
}

var (
	contactsMu sync.Mutex
	contacts   = map[int64]contactCache{}
)

const contactsTTL = 5 * time.Minute

// handleMailContacts suggests addresses for the recipient fields: people
// the user wrote to (counted three times) and people who wrote to them,
// from the latest 500 messages of Sent and of the inbox.
func (s *Server) handleMailContacts(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	contactsMu.Lock()
	c, ok := contacts[mb.ID]
	contactsMu.Unlock()
	if !ok || time.Since(c.at) > contactsTTL {
		c = contactCache{at: time.Now(), list: s.collectContacts(r.Context(), mb)}
		contactsMu.Lock()
		contacts[mb.ID] = c
		contactsMu.Unlock()
	}
	writeJSON(w, c.list)
}

func (s *Server) collectContacts(ctx context.Context, mb *store.Mailbox) []contact {
	mine := map[string]bool{}
	for _, id := range s.identities(ctx, mb) {
		mine[id.Address] = true
	}
	all := map[string]*contact{}
	add := func(a webmail.Address, weight int, ts int64) {
		addr := strings.ToLower(a.Address)
		if addr == "" || mine[addr] || automated(addr) {
			return
		}
		c := all[addr]
		if c == nil {
			c = &contact{Address: addr}
			all[addr] = c
		}
		c.score += weight
		if ts >= c.last {
			c.last = ts
			if a.Name != "" {
				c.Name = a.Name
			}
		} else if c.Name == "" {
			c.Name = a.Name
		}
	}
	folders := []struct {
		attr   imap.MailboxAttr
		inbox  bool
		weight int
	}{{attr: imap.MailboxAttrSent, weight: 3}, {inbox: true, weight: 1}}
	for _, fd := range folders {
		var name string
		if fd.inbox {
			name = "INBOX"
		} else if f, err := s.App.Mail.FolderBySpecialUse(ctx, mb.ID, fd.attr); err == nil {
			name = f.Name
		} else {
			continue
		}
		f, err := s.App.Mail.Folder(ctx, mb.ID, name)
		if err != nil {
			continue
		}
		_, list, err := s.App.Mail.ListMessages(ctx, f, 0, 500)
		if err != nil {
			continue
		}
		for _, sm := range list {
			raw, err := s.App.Mail.ReadPrefix(sm.Blob, 16<<10)
			if err != nil {
				continue
			}
			env := webmail.ParseEnvelope(webmail.HeaderOf(raw))
			ts := sm.Date.Unix()
			if fd.inbox {
				if env.From != nil {
					add(*env.From, fd.weight, ts)
				}
				continue
			}
			for _, list := range [][]webmail.Address{env.To, env.Cc, env.Bcc} {
				for _, a := range list {
					add(a, fd.weight, ts)
				}
			}
		}
	}
	out := make([]contact, 0, len(all))
	for _, c := range all {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].last > out[j].last
	})
	if len(out) > 300 {
		out = out[:300]
	}
	return out
}

// automated reports addresses nobody writes to.
func automated(addr string) bool {
	local, _, _ := strings.Cut(addr, "@")
	for _, p := range []string{"noreply", "no-reply", "donotreply", "do-not-reply", "mailer-daemon", "postmaster", "bounce"} {
		if strings.Contains(local, p) {
			return true
		}
	}
	return false
}
