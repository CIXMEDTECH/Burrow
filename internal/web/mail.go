package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/mailstore"
	"burrow/internal/store"
	"burrow/internal/webmail"
)

// The webmail API. Every call works on the signed-in user's own mailbox;
// folders are named as in IMAP ("INBOX", "Sent", "Projects/2026").

func (s *Server) mailRoutes(mux *http.ServeMux) {
	u := s.requireUser
	mux.HandleFunc("GET /api/mail/folders", u(s.handleMailFolders))
	mux.HandleFunc("POST /api/mail/folders", u(s.handleMailFolderCreate))
	mux.HandleFunc("POST /api/mail/folders/rename", u(s.handleMailFolderRename))
	mux.HandleFunc("POST /api/mail/folders/delete", u(s.handleMailFolderDelete))
	mux.HandleFunc("POST /api/mail/folders/empty", u(s.handleMailFolderEmpty))
	mux.HandleFunc("GET /api/mail/messages", u(s.handleMailList))
	mux.HandleFunc("GET /api/mail/message", u(s.handleMailMessage))
	mux.HandleFunc("GET /api/mail/message/html", u(s.handleMailHTML))
	mux.HandleFunc("GET /api/mail/message/raw", u(s.handleMailRaw))
	mux.HandleFunc("GET /api/mail/message/part", u(s.handleMailPart))
	mux.HandleFunc("POST /api/mail/messages/flags", u(s.handleMailFlags))
	mux.HandleFunc("POST /api/mail/messages/move", u(s.handleMailMove))
	mux.HandleFunc("POST /api/mail/messages/delete", u(s.handleMailDelete))
	mux.HandleFunc("GET /api/mail/identities", u(s.handleMailIdentities))
	mux.HandleFunc("POST /api/mail/send", u(s.handleMailSend))
	mux.HandleFunc("POST /api/mail/drafts", u(s.handleMailDraft))
	mux.HandleFunc("POST /api/mail/uploads", u(s.handleMailUpload))
	mux.HandleFunc("POST /api/mail/preview", u(s.handleMailPreview))
	mux.HandleFunc("GET /api/mail/prefs", u(s.handleMailPrefs))
	mux.HandleFunc("PUT /api/mail/prefs", s.requireOwner(s.handleMailPrefsUpdate))
	mux.HandleFunc("GET /api/mail/contacts", u(s.handleMailContacts))
	mux.HandleFunc("DELETE /api/mail/uploads/{id}", u(s.handleMailUploadDelete))
}

// ---- folders ----

var roleOf = map[string]string{
	string(imap.MailboxAttrDrafts):  "drafts",
	string(imap.MailboxAttrSent):    "sent",
	string(imap.MailboxAttrJunk):    "junk",
	string(imap.MailboxAttrTrash):   "trash",
	string(imap.MailboxAttrArchive): "archive",
}

var roleOrder = map[string]int{"inbox": 0, "drafts": 1, "sent": 2, "archive": 3, "junk": 4, "trash": 5}

func folderRole(f *mailstore.FolderInfo) string {
	if f.Name == "INBOX" {
		return "inbox"
	}
	return roleOf[f.SpecialUse]
}

type folderJSON struct {
	Name    string `json:"name"`
	Role    string `json:"role"`
	Total   uint32 `json:"total"`
	Unread  uint32 `json:"unread"`
	UIDNext uint32 `json:"uid_next"`
}

func (s *Server) handleMailFolders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb := userFrom(r)
	folders, err := s.App.Mail.Folders(ctx, mb.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]folderJSON, 0, len(folders))
	for _, f := range folders {
		st, err := s.App.Mail.Status(ctx, f.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, folderJSON{Name: f.Name, Role: folderRole(f), Total: st.Messages, Unread: st.Unseen, UIDNext: uint32(f.UIDNext)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, oki := roleOrder[out[i].Role]
		rj, okj := roleOrder[out[j].Role]
		switch {
		case oki && okj:
			return ri < rj
		case oki != okj:
			return oki
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	me, _ := s.App.Store.MailboxByID(ctx, mb.ID)
	if me == nil {
		me = mb
	}
	writeJSON(w, map[string]any{"folders": out, "used_bytes": me.UsedBytes, "quota_bytes": me.QuotaBytes})
}

func validFolderName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("请输入文件夹名称")
	}
	if len(name) > 200 {
		return errors.New("名称太长")
	}
	if strings.EqualFold(name, "INBOX") || strings.HasPrefix(strings.ToUpper(name), "INBOX/") {
		return errors.New("这个名称已被收件箱使用")
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '*' || r == '%' || r == '"' || r == '\\' {
			return errors.New("名称里不能有 * % \" \\ 或控制字符")
		}
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return errors.New("名称不能以 / 开头或结尾")
	}
	return nil
}

type folderIn struct {
	Name    string `json:"name"`
	NewName string `json:"new_name"`
}

func (s *Server) handleMailFolderCreate(w http.ResponseWriter, r *http.Request) {
	var in folderIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := validFolderName(in.Name); err != nil {
		writeErr(w, err)
		return
	}
	err := s.App.Mail.CreateFolder(r.Context(), userFrom(r).ID, strings.TrimSpace(in.Name), "")
	if errors.Is(err, mailstore.ErrFolderExists) {
		writeError(w, http.StatusConflict, "已经有同名的文件夹")
		return
	} else if err != nil {
		writeErr(w, err)
		return
	}
	s.audit(r, store.AuditFolder, "新建文件夹 "+strings.TrimSpace(in.Name))
	writeJSON(w, map[string]any{"ok": true})
}

// userFolder returns a folder of the signed-in user that they may rename
// or delete (not INBOX or a special-use folder).
func (s *Server) userFolder(r *http.Request, name string) (*mailstore.FolderInfo, error) {
	f, err := s.App.Mail.Folder(r.Context(), userFrom(r).ID, name)
	if err != nil {
		return nil, errors.New("找不到这个文件夹")
	}
	if folderRole(f) != "" {
		return nil, errors.New("系统文件夹不能改名或删除")
	}
	return f, nil
}

func (s *Server) handleMailFolderRename(w http.ResponseWriter, r *http.Request) {
	var in folderIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.userFolder(r, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := validFolderName(in.NewName); err != nil {
		writeErr(w, err)
		return
	}
	err = s.App.Mail.RenameFolder(r.Context(), userFrom(r).ID, f.Name, strings.TrimSpace(in.NewName))
	if errors.Is(err, mailstore.ErrFolderExists) {
		writeError(w, http.StatusConflict, "已经有同名的文件夹")
		return
	} else if err != nil {
		writeErr(w, err)
		return
	}
	s.audit(r, store.AuditFolder, "把文件夹 "+f.Name+" 改名为 "+strings.TrimSpace(in.NewName))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMailFolderDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb := userFrom(r)
	var in folderIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.userFolder(r, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	// Children go first, deepest first.
	all, err := s.App.Mail.Folders(ctx, mb.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	var names []string
	for _, c := range all {
		if strings.HasPrefix(c.Name, f.Name+"/") && folderRole(c) == "" {
			names = append(names, c.Name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, n := range append(names, f.Name) {
		if err := s.App.Mail.DeleteFolder(ctx, mb.ID, n); err != nil && !errors.Is(err, mailstore.ErrNoFolder) {
			writeErr(w, err)
			return
		}
	}
	s.audit(r, store.AuditFolder, "删除文件夹 "+f.Name+"（连同里面的邮件）")
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMailFolderEmpty(w http.ResponseWriter, r *http.Request) {
	var in folderIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.App.Mail.Folder(r.Context(), userFrom(r).ID, in.Name)
	if err != nil {
		writeError(w, http.StatusNotFound, "找不到这个文件夹")
		return
	}
	if role := folderRole(f); role != "trash" && role != "junk" {
		writeError(w, http.StatusBadRequest, "只能清空“已删除”和“垃圾邮件”")
		return
	}
	st, _ := s.App.Mail.Status(r.Context(), f.ID)
	if err := s.App.Mail.EmptyFolder(r.Context(), f); err != nil {
		writeErr(w, err)
		return
	}
	if st != nil {
		s.audit(r, store.AuditDelete, fmt.Sprintf("清空 %s（%d 封，彻底删除）", f.Name, st.Messages))
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- messages ----

func (s *Server) folderParam(r *http.Request, name string) (*mailstore.FolderInfo, error) {
	if name == "" {
		name = "INBOX"
	}
	f, err := s.App.Mail.Folder(r.Context(), userFrom(r).ID, name)
	if err != nil {
		return nil, errNoFolder
	}
	return f, nil
}

var (
	errNoFolder  = errors.New("找不到这个文件夹")
	errNoMessage = errors.New("找不到这封邮件，可能已被移动或删除")
)

func writeMailErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoFolder), errors.Is(err, errNoMessage):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, mailstore.ErrQuotaExceeded):
		writeError(w, http.StatusBadRequest, "邮箱空间已满")
	default:
		writeErr(w, err)
	}
}

type summaryJSON struct {
	UID         uint32            `json:"uid"`
	From        *webmail.Address  `json:"from"`
	To          []webmail.Address `json:"to"`
	Subject     string            `json:"subject"`
	Date        int64             `json:"date"`
	Received    int64             `json:"received"`
	Size        int64             `json:"size"`
	Seen        bool              `json:"seen"`
	Flagged     bool              `json:"flagged"`
	Answered    bool              `json:"answered"`
	Forwarded   bool              `json:"forwarded"`
	Draft       bool              `json:"draft"`
	Attachments bool              `json:"attachments"`
	Snippet     string            `json:"snippet"`
}

const forwardedFlag = imap.Flag("$Forwarded")

func (s *Server) summary(sm *mailstore.StoredMessage) summaryJSON {
	out := summaryJSON{
		UID: uint32(sm.UID), Received: sm.Date.Unix(), Size: sm.Size, To: []webmail.Address{},
		Seen: sm.Has(imap.FlagSeen), Flagged: sm.Has(imap.FlagFlagged), Answered: sm.Has(imap.FlagAnswered),
		Forwarded: sm.Has(forwardedFlag), Draft: sm.Has(imap.FlagDraft),
	}
	raw, err := s.App.Mail.ReadPrefix(sm.Blob, 256<<10)
	if err != nil {
		return out
	}
	msg := webmail.Parse(raw)
	out.From, out.To, out.Subject, out.Date = msg.From, msg.To, msg.Subject, msg.Date
	out.Attachments = msg.HasAttachments()
	out.Snippet = msg.Snippet(140)
	if out.Date == 0 {
		out.Date = out.Received
	}
	return out
}

func (s *Server) handleMailList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := s.folderParam(r, q.Get("folder"))
	if err != nil {
		writeMailErr(w, err)
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var total int
	var list []*mailstore.StoredMessage
	if search := strings.ToLower(strings.TrimSpace(q.Get("q"))); search != "" {
		list, err = s.App.Mail.SearchMessages(r.Context(), f, 200, func(h []byte) bool {
			env := webmail.ParseEnvelope(webmail.HeaderOf(h))
			return env.Matches(search)
		})
		total = len(list)
	} else {
		total, list, err = s.App.Mail.ListMessages(r.Context(), f, offset, limit)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]summaryJSON, 0, len(list))
	for _, sm := range list {
		out = append(out, s.summary(sm))
	}
	writeJSON(w, map[string]any{"folder": f.Name, "total": total, "messages": out})
}

// loadMessage finds a message of the signed-in user and parses it.
func (s *Server) loadMessage(r *http.Request, folder string, uid uint32) (*mailstore.FolderInfo, *mailstore.StoredMessage, []byte, error) {
	f, err := s.folderParam(r, folder)
	if err != nil {
		return nil, nil, nil, err
	}
	sm, err := s.App.Mail.Message(r.Context(), f, imap.UID(uid))
	if err != nil {
		return nil, nil, nil, errNoMessage
	}
	fh, err := s.App.Mail.OpenBlob(sm.Blob)
	if err != nil {
		return nil, nil, nil, errNoMessage
	}
	defer fh.Close()
	raw, err := io.ReadAll(fh)
	if err != nil {
		return nil, nil, nil, err
	}
	return f, sm, raw, nil
}

func uidParam(r *http.Request) uint32 {
	n, _ := strconv.ParseUint(r.URL.Query().Get("uid"), 10, 32)
	return uint32(n)
}

func (s *Server) handleMailMessage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, sm, raw, err := s.loadMessage(r, q.Get("folder"), uidParam(r))
	if err != nil {
		writeMailErr(w, err)
		return
	}
	msg := webmail.Parse(raw)
	// An admin looking into someone else's mailbox leaves messages unread.
	peek := q.Get("peek") == "1" || actorFrom(r) != nil
	if actorFrom(r) != nil {
		s.audit(r, store.AuditRead, auditMessage(f.Name, msg.Subject, msg.From))
	}
	if !sm.Has(imap.FlagSeen) && !peek {
		if err := s.App.Mail.UpdateFlags(r.Context(), f, []imap.UID{sm.UID}, []imap.Flag{imap.FlagSeen}, nil); err == nil {
			sm.Flags = append(sm.Flags, imap.FlagSeen)
		}
	}
	sum := s.summary(sm)
	remote := false
	if msg.HTML != "" {
		_, remote = msg.HTMLDocument()
	}
	writeJSON(w, map[string]any{
		"folder": f.Name, "uid": sum.UID, "received": sum.Received, "size": sum.Size,
		"seen": sum.Seen, "flagged": sum.Flagged, "answered": sum.Answered, "forwarded": sum.Forwarded, "draft": sum.Draft,
		"from": msg.From, "to": msg.To, "cc": msg.Cc, "bcc": msg.Bcc, "reply_to": msg.ReplyTo,
		"subject": msg.Subject, "date": sum.Date, "message_id": msg.MessageID,
		"in_reply_to": msg.InReplyTo, "references": msg.References,
		"text":           msg.PlainText(),
		"text_from_html": strings.TrimSpace(msg.Text) == "" && msg.HTML != "",
		"has_html":       msg.HTML != "",
		"remote_content": remote,
		"attachments":    msg.Attachments,
		"compose_format": composeFormatOf(raw),
	})
}

func (s *Server) handleMailHTML(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, _, raw, err := s.loadMessage(r, q.Get("folder"), uidParam(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	msg := webmail.Parse(raw)
	if msg.HTML == "" {
		http.Error(w, "没有 HTML 内容", http.StatusNotFound)
		return
	}
	doc, _ := msg.HTMLDocument()
	remote := ""
	if q.Get("remote") == "1" {
		remote = " https: http:"
	}
	h := w.Header()
	// Mail HTML never runs: no scripts (sandbox without allow-scripts and
	// default-src 'none'), no forms, frames or plugins, and no network
	// access except data: URIs unless the reader allowed remote images.
	// allow-same-origin only lets the web client size the frame to its
	// content; without scripts the message itself cannot use it.
	h.Set("Content-Security-Policy", "default-src 'none'; img-src data:"+remote+"; style-src 'unsafe-inline'"+remote+
		"; font-src data:"+remote+"; media-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"+
		"; sandbox allow-same-origin allow-popups allow-popups-to-escape-sandbox")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	io.WriteString(w, doc)
}

func attachmentDisposition(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return "attachment"
}

func (s *Server) handleMailRaw(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, _, raw, err := s.loadMessage(r, q.Get("folder"), uidParam(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	env := webmail.ParseEnvelope(webmail.HeaderOf(raw))
	s.audit(r, store.AuditRaw, "下载原始邮件："+auditMessage(q.Get("folder"), env.Subject, env.From))
	name := strings.TrimSpace(env.Subject)
	if name == "" {
		name = "邮件"
	}
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	h := w.Header()
	h.Set("Content-Type", "message/rfc822")
	h.Set("Content-Disposition", attachmentDisposition(name+".eml"))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	w.Write(raw)
}

func (s *Server) handleMailPart(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, _, raw, err := s.loadMessage(r, q.Get("folder"), uidParam(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	a, body, ok := webmail.Parse(raw).Part(q.Get("part"))
	if !ok {
		http.Error(w, "找不到这个附件", http.StatusNotFound)
		return
	}
	s.audit(r, store.AuditRaw, "下载附件 "+a.Filename+"（"+folderOr(q.Get("folder"))+"）")
	h := w.Header()
	// Always a download: an HTML or SVG attachment must never be shown
	// as a page of this site.
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", attachmentDisposition(a.Filename))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}

type uidsIn struct {
	Folder string   `json:"folder"`
	UIDs   []uint32 `json:"uids"`
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
	To     string   `json:"to"`
}

func (in *uidsIn) imapUIDs() []imap.UID {
	out := make([]imap.UID, 0, len(in.UIDs))
	for _, u := range in.UIDs {
		if u > 0 {
			out = append(out, imap.UID(u))
		}
	}
	return out
}

var webFlags = map[string]imap.Flag{
	"seen": imap.FlagSeen, "flagged": imap.FlagFlagged, "answered": imap.FlagAnswered, "forwarded": forwardedFlag,
}

func flagList(names []string) ([]imap.Flag, error) {
	var out []imap.Flag
	for _, n := range names {
		f, ok := webFlags[n]
		if !ok {
			return nil, fmt.Errorf("不支持的标记 %q", n)
		}
		out = append(out, f)
	}
	return out, nil
}

func (s *Server) handleMailFlags(w http.ResponseWriter, r *http.Request) {
	var in uidsIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.folderParam(r, in.Folder)
	if err != nil {
		writeMailErr(w, err)
		return
	}
	add, err := flagList(in.Add)
	if err != nil {
		writeErr(w, err)
		return
	}
	remove, err := flagList(in.Remove)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.Mail.UpdateFlags(r.Context(), f, in.imapUIDs(), add, remove); err != nil {
		writeMailErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMailMove(w http.ResponseWriter, r *http.Request) {
	var in uidsIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.folderParam(r, in.Folder)
	if err != nil {
		writeMailErr(w, err)
		return
	}
	dest, err := s.folderParam(r, in.To)
	if err != nil || in.To == "" {
		writeError(w, http.StatusNotFound, "找不到目标文件夹")
		return
	}
	if err := s.App.Mail.MoveMessages(r.Context(), f, in.imapUIDs(), dest); err != nil {
		writeMailErr(w, err)
		return
	}
	s.audit(r, store.AuditMove, fmt.Sprintf("%d 封：%s → %s", len(in.imapUIDs()), f.Name, dest.Name))
	writeJSON(w, map[string]any{"ok": true})
}

// handleMailDelete moves messages to Trash, or deletes them for good when
// they already are in Trash.
func (s *Server) handleMailDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in uidsIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := s.folderParam(r, in.Folder)
	if err != nil {
		writeMailErr(w, err)
		return
	}
	trash, terr := s.App.Mail.FolderBySpecialUse(ctx, f.MailboxID, imap.MailboxAttrTrash)
	if terr != nil || trash.ID == f.ID {
		if err := s.App.Mail.RemoveMessages(ctx, f, in.imapUIDs()); err != nil {
			writeMailErr(w, err)
			return
		}
		s.audit(r, store.AuditDelete, fmt.Sprintf("彻底删除 %d 封（%s）", len(in.imapUIDs()), f.Name))
		writeJSON(w, map[string]any{"ok": true, "permanent": true})
		return
	}
	if err := s.App.Mail.MoveMessages(ctx, f, in.imapUIDs(), trash); err != nil {
		writeMailErr(w, err)
		return
	}
	s.audit(r, store.AuditDelete, fmt.Sprintf("%d 封移到“已删除”（%s）", len(in.imapUIDs()), f.Name))
	writeJSON(w, map[string]any{"ok": true, "permanent": false})
}

// ---- writing ----

// identities are the addresses a user may send as: their own and the
// aliases that deliver to them (the same rule as SMTP submission).
func (s *Server) identities(ctx context.Context, mb *store.Mailbox) []webmail.Address {
	out := []webmail.Address{{Name: mb.DisplayName, Address: mb.Address()}}
	aliases, _ := s.App.Store.AliasesTargeting(ctx, mb.Address())
	for _, a := range aliases {
		out = append(out, webmail.Address{Name: mb.DisplayName, Address: a.Address()})
	}
	return out
}

func (s *Server) handleMailIdentities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.identities(r.Context(), userFrom(r)))
}

type msgRef struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
}

type attachRef struct {
	Upload string `json:"upload,omitempty"`
	Folder string `json:"folder,omitempty"`
	UID    uint32 `json:"uid,omitempty"`
	Part   string `json:"part,omitempty"`
}

type composeIn struct {
	From        string      `json:"from"`
	To          []string    `json:"to"`
	Cc          []string    `json:"cc"`
	Bcc         []string    `json:"bcc"`
	Subject     string      `json:"subject"`
	Text        string      `json:"text"`
	Format      string      `json:"format"` // "markdown" or "plain" (default)
	Attachments []attachRef `json:"attachments"`
	ReplyTo     *msgRef     `json:"reply_to"`
	Forward     *msgRef     `json:"forward"`
	InReplyTo   []string    `json:"in_reply_to"`
	References  []string    `json:"references"`
	DraftUID    uint32      `json:"draft_uid"`
}

func readCompose(r *http.Request, in *composeIn) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(in); err != nil {
		return errors.New("请求格式不对")
	}
	return nil
}

// buildDraft turns the compose form into a message. For drafts the
// recipients may be empty.
func (s *Server) buildDraft(r *http.Request, in *composeIn, draft bool) (*webmail.Draft, []string, error) {
	ctx := r.Context()
	mb := userFrom(r)
	d := &webmail.Draft{Subject: strings.TrimSpace(in.Subject), Text: in.Text}
	if len(d.Subject) > 900 {
		d.Subject = d.Subject[:900]
	}
	if in.Format == store.FormatMarkdown && strings.TrimSpace(in.Text) != "" {
		d.HTML = webmail.MarkdownToHTML(in.Text)
	}
	if draft {
		d.ComposeFormat = store.FormatPlain
		if in.Format == store.FormatMarkdown {
			d.ComposeFormat = store.FormatMarkdown
		}
	}
	from := strings.ToLower(strings.TrimSpace(in.From))
	if from == "" {
		from = mb.Address()
	}
	for _, id := range s.identities(ctx, mb) {
		if id.Address == from {
			d.From = id
		}
	}
	if d.From.Address == "" {
		return nil, nil, fmt.Errorf("不能用 %s 发信", from)
	}
	var err error
	if d.To, err = webmail.ParseAddresses(in.To); err != nil {
		return nil, nil, err
	}
	if d.Cc, err = webmail.ParseAddresses(in.Cc); err != nil {
		return nil, nil, err
	}
	if d.Bcc, err = webmail.ParseAddresses(in.Bcc); err != nil {
		return nil, nil, err
	}
	var rcpts []string
	seen := map[string]bool{}
	for _, list := range [][]webmail.Address{d.To, d.Cc, d.Bcc} {
		for _, a := range list {
			if !seen[a.Address] {
				seen[a.Address] = true
				rcpts = append(rcpts, a.Address)
			}
		}
	}
	if !draft && len(rcpts) == 0 {
		return nil, nil, errors.New("请填写收件人")
	}
	if len(rcpts) > 100 {
		return nil, nil, errors.New("收件人太多，一次最多 100 个")
	}

	d.InReplyTo, d.References = cleanIDs(in.InReplyTo), cleanIDs(in.References)
	if in.ReplyTo != nil && in.ReplyTo.UID > 0 {
		if _, _, raw, err := s.loadMessage(r, in.ReplyTo.Folder, in.ReplyTo.UID); err == nil {
			orig := webmail.ParseEnvelope(webmail.HeaderOf(raw))
			if orig.MessageID != "" {
				d.InReplyTo = []string{orig.MessageID}
				d.References = append(append([]string{}, orig.References...), orig.MessageID)
			}
		}
	}
	if n := len(d.References); n > 20 {
		d.References = append(d.References[:1:1], d.References[n-19:]...)
	}

	var total int64
	parsed := map[string]*webmail.Message{}
	for _, ref := range in.Attachments {
		var file *webmail.File
		if ref.Upload != "" {
			if file, err = s.loadUpload(mb.ID, ref.Upload); err != nil {
				return nil, nil, err
			}
		} else {
			key := ref.Folder + "\x00" + strconv.FormatUint(uint64(ref.UID), 10)
			msg := parsed[key]
			if msg == nil {
				_, _, raw, err := s.loadMessage(r, ref.Folder, ref.UID)
				if err != nil {
					return nil, nil, errors.New("原邮件找不到了，它的附件没法带上")
				}
				msg = webmail.Parse(raw)
				parsed[key] = msg
			}
			a, body, ok := msg.Part(ref.Part)
			if !ok {
				return nil, nil, errors.New("原邮件的附件找不到了")
			}
			file = &webmail.File{Name: a.Filename, ContentType: a.ContentType, Data: body}
		}
		total += int64(len(file.Data))
		d.Files = append(d.Files, *file)
	}
	if max := s.App.Store.MaxMessageBytes(); total*4/3 > max {
		return nil, nil, fmt.Errorf("附件太大，邮件最大 %d MB", max>>20)
	}
	return d, rcpts, nil
}

func cleanIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		id = strings.Trim(strings.TrimSpace(id), "<>")
		if id != "" && !strings.ContainsAny(id, " \r\n<>") && len(id) < 250 {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) handleMailSend(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb := userFrom(r)
	var in composeIn
	if err := readCompose(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	d, rcpts, err := s.buildDraft(r, &in, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	raw, err := d.Build()
	if err != nil {
		writeErr(w, err)
		return
	}
	signed, warn, err := s.App.Deliver(ctx, mb, d.From.Address, rcpts, raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	if actor := actorFrom(r); actor != nil {
		s.App.Events.Info("smtp", "管理员 %s 以 %s 的身份通过网页发信 → %s", actor.Address(), d.From.Address, strings.Join(rcpts, ", "))
		s.audit(r, store.AuditSend, fmt.Sprintf("“%s” → %s", subjectOr(d.Subject), strings.Join(rcpts, ", ")))
	} else {
		s.App.Events.Info("smtp", "%s 通过网页发信 → %s", d.From.Address, strings.Join(rcpts, ", "))
	}

	// Everything below is bookkeeping: the message is already on its way.
	if sent, err := s.App.Mail.FolderBySpecialUse(ctx, mb.ID, imap.MailboxAttrSent); err == nil {
		copy := append([]byte(webmail.BccHeader(d.Bcc)), signed...)
		if _, err := s.App.Mail.AppendReader(ctx, sent, bytes.NewReader(copy), mailstore.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}}); err != nil {
			msg := "已发出，但没能存进“已发送”"
			if errors.Is(err, mailstore.ErrQuotaExceeded) {
				msg += "：邮箱空间已满"
			}
			if warn == "" {
				warn = msg
			}
		}
	}
	mark := func(ref *msgRef, flag imap.Flag) {
		if ref == nil || ref.UID == 0 {
			return
		}
		if f, err := s.folderParam(r, ref.Folder); err == nil {
			s.App.Mail.UpdateFlags(ctx, f, []imap.UID{imap.UID(ref.UID)}, []imap.Flag{flag}, nil)
		}
	}
	mark(in.ReplyTo, imap.FlagAnswered)
	mark(in.Forward, forwardedFlag)
	if in.DraftUID > 0 {
		if drafts, err := s.App.Mail.FolderBySpecialUse(ctx, mb.ID, imap.MailboxAttrDrafts); err == nil {
			s.App.Mail.RemoveMessages(ctx, drafts, []imap.UID{imap.UID(in.DraftUID)})
		}
	}
	for _, a := range in.Attachments {
		if a.Upload != "" {
			s.removeUpload(mb.ID, a.Upload)
		}
	}
	writeJSON(w, map[string]any{"ok": true, "warning": warn})
}

func (s *Server) handleMailDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb := userFrom(r)
	var in composeIn
	if err := readCompose(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	drafts, err := s.App.Mail.FolderBySpecialUse(ctx, mb.ID, imap.MailboxAttrDrafts)
	if err != nil {
		writeError(w, http.StatusBadRequest, "没有“草稿”文件夹")
		return
	}
	d, _, err := s.buildDraft(r, &in, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	raw, err := d.Build()
	if err != nil {
		writeErr(w, err)
		return
	}
	raw = append([]byte(webmail.BccHeader(d.Bcc)), raw...)
	res, err := s.App.Mail.AppendReader(ctx, drafts, bytes.NewReader(raw), mailstore.AppendOptions{Flags: []imap.Flag{imap.FlagSeen, imap.FlagDraft}})
	if err != nil {
		writeMailErr(w, err)
		return
	}
	if in.DraftUID > 0 && imap.UID(in.DraftUID) != res.UID {
		s.App.Mail.RemoveMessages(ctx, drafts, []imap.UID{imap.UID(in.DraftUID)})
	}
	if in.DraftUID == 0 {
		s.audit(r, store.AuditDraft, "“"+subjectOr(d.Subject)+"”")
	}
	for _, a := range in.Attachments {
		if a.Upload != "" {
			s.removeUpload(mb.ID, a.Upload)
		}
	}
	saved := webmail.Parse(raw)
	atts := []webmail.Attachment{}
	for _, a := range saved.Attachments {
		if !a.Inline {
			atts = append(atts, a)
		}
	}
	writeJSON(w, map[string]any{"ok": true, "uid": uint32(res.UID), "folder": drafts.Name, "attachments": atts})
}

// ---- audit helpers ----

func subjectOr(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "（无主题）"
	}
	return s
}

func folderOr(name string) string {
	if name == "" {
		return "INBOX"
	}
	return name
}

func auditMessage(folder, subject string, from *webmail.Address) string {
	out := folderOr(folder) + " · “" + subjectOr(subject) + "”"
	if from != nil && from.Address != "" {
		out += " · 来自 " + from.Address
	}
	return out
}
