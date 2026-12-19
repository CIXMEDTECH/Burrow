package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"burrow/internal/store"
	"burrow/internal/util"
)

// Admins can open any mailbox from the admin console. The visit is a
// separate web session that belongs to the mailbox and names the admin
// as its actor; the admin's own session waits in another cookie. While
// inside, the admin can read and send mail but cannot change the
// account's settings or use the admin console, opened messages stay
// unread, and everything is written to the audit log.

func (s *Server) impersonateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/mailboxes/{id}/enter", s.requireAdmin(s.handleEnterMailbox))
	mux.HandleFunc("GET /api/admin/audit", s.requireAdmin(s.handleAudit))
	mux.HandleFunc("GET /api/account/admin-access", s.requireOwner(s.handleMyAdminAccess))
}

func (s *Server) handleEnterMailbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admin := userFrom(r)
	target, err := s.App.Store.MailboxByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if target.ID == admin.ID {
		writeError(w, http.StatusBadRequest, "这是你自己的邮箱，直接打开“邮件”就行")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	readJSON(r, &in)
	reason := strings.TrimSpace(strings.ReplaceAll(in.Reason, "\n", " "))
	if utf8.RuneCountInString(reason) > 200 {
		reason = string([]rune(reason)[:200])
	}
	own, err := r.Cookie(sessionCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "请先登录")
		return
	}

	tok := util.RandomToken(32)
	now := time.Now()
	ws := &store.WebSession{
		ID: tokenHash(tok), MailboxID: target.ID, ActorID: admin.ID, CreatedAt: now.Unix(), ExpiresAt: now.Add(enterTTL).Unix(),
		IP: s.clientIP(r).String(), UserAgent: truncate(r.UserAgent(), 200),
	}
	if err := s.App.Store.CreateWebSession(ctx, ws); err != nil {
		writeErr(w, err)
		return
	}
	s.setCookie(w, r, returnCookie, own.Value, now.Add(sessionTTL))
	s.setCookie(w, r, sessionCookie, tok, now.Add(enterTTL))

	ss := &session{ID: ws.ID, User: target, Actor: admin, ExpiresAt: ws.ExpiresAt}
	detail := "原因：" + reason
	if reason == "" {
		detail = "未填写原因"
	}
	s.auditSession(r, ss, store.AuditEnter, detail)
	s.App.Events.Info("auth", "管理员 %s 进入了 %s 的邮箱（%s）", admin.Address(), target.Address(), detail)
	writeJSON(w, map[string]any{"ok": true, "expires_at": ws.ExpiresAt})
}

// handleLeaveMailbox ends an admin's visit and brings back the admin's
// own session. It works even after the visit has run out.
func (s *Server) handleLeaveMailbox(w http.ResponseWriter, r *http.Request) {
	ss := s.currentSession(r)
	if ss != nil && ss.Actor == nil {
		writeJSON(w, map[string]any{"ok": true, "restored": true, "is_admin": ss.User.IsAdmin()})
		return
	}
	if ss != nil {
		s.auditSession(r, ss, store.AuditLeave, "")
		s.App.Store.DeleteWebSession(r.Context(), ss.ID)
		clearCookie(w, sessionCookie)
	}
	back := s.restoreAdmin(w, r)
	if back == nil {
		clearCookie(w, sessionCookie)
		writeJSON(w, map[string]any{"ok": true, "restored": false})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "restored": true, "is_admin": back.User.IsAdmin()})
}

// restoreAdmin swaps the waiting admin session back into the session
// cookie. It returns nil if there is none or it is no longer valid.
func (s *Server) restoreAdmin(w http.ResponseWriter, r *http.Request) *session {
	c, err := r.Cookie(returnCookie)
	if err != nil {
		return nil
	}
	clearCookie(w, returnCookie)
	back := s.lookupSession(r.Context(), c.Value)
	if back == nil || back.Actor != nil {
		return nil
	}
	s.setCookie(w, r, sessionCookie, c.Value, time.Unix(back.ExpiresAt, 0))
	return back
}

// audit records what an admin did inside someone else's mailbox. It does
// nothing for the mailbox's own user.
func (s *Server) audit(r *http.Request, action, detail string) {
	if ss := sessionFrom(r); ss != nil && ss.Actor != nil {
		s.auditSession(r, ss, action, detail)
	}
}

func (s *Server) auditSession(r *http.Request, ss *session, action, detail string) {
	if utf8.RuneCountInString(detail) > 500 {
		detail = string([]rune(detail)[:500]) + "…"
	}
	visit := ss.ID
	if len(visit) > 12 {
		visit = visit[:12]
	}
	err := s.App.Store.AddAudit(r.Context(), &store.AuditEntry{
		ActorID: ss.Actor.ID, Actor: ss.Actor.Address(), TargetID: ss.User.ID, Target: ss.User.Address(),
		Visit: visit, Action: action, Detail: detail, IP: s.clientIP(r).String(),
	})
	if err != nil {
		s.App.Events.Error("system", "没能写入审计日志：%v", err)
	}
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	target, _ := strconv.ParseInt(q.Get("mailbox"), 10, 64)
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := s.App.Store.ListAudit(r.Context(), store.AuditFilter{TargetID: target, Action: q.Get("action"), BeforeID: before, Limit: limit})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, list)
}

// handleMyAdminAccess lists admin visits to the signed-in user's mailbox,
// unless the admins chose to hide them.
func (s *Server) handleMyAdminAccess(w http.ResponseWriter, r *http.Request) {
	if s.App.Store.GetBool(store.KeyHideAdminAccess) {
		writeJSON(w, map[string]any{"shown": false, "visits": []any{}})
		return
	}
	list, err := s.App.Store.ListAudit(r.Context(), store.AuditFilter{TargetID: userFrom(r).ID, Action: store.AuditEnter, Limit: 50})
	if err != nil {
		writeErr(w, err)
		return
	}
	visits := make([]map[string]any, 0, len(list))
	for _, e := range list {
		visits = append(visits, map[string]any{"ts": e.TS, "actor": e.Actor, "detail": e.Detail})
	}
	writeJSON(w, map[string]any{"shown": true, "visits": visits})
}
