package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"burrow/internal/auth"
	"burrow/internal/store"
	"burrow/internal/util"
)

const (
	sessionCookie = "burrow_session"
	sessionTTL    = 7 * 24 * time.Hour
	// returnCookie keeps the admin's own session while they are inside
	// someone else's mailbox, so that they can go back without logging in.
	returnCookie = "burrow_return"
	// enterTTL is how long an admin stays inside another mailbox.
	enterTTL = 2 * time.Hour
)

type ctxKey int

const (
	userKey ctxKey = 1
	sessKey ctxKey = 2
)

// session is a signed-in browser.
type session struct {
	ID        string
	User      *store.Mailbox
	Actor     *store.Mailbox // the admin who opened User's mailbox, or nil
	ExpiresAt int64
}

func userFrom(r *http.Request) *store.Mailbox {
	mb, _ := r.Context().Value(userKey).(*store.Mailbox)
	return mb
}

func sessionFrom(r *http.Request) *session {
	ss, _ := r.Context().Value(sessKey).(*session)
	return ss
}

// actorFrom returns the admin acting inside the signed-in mailbox, or nil.
func actorFrom(r *http.Request) *store.Mailbox {
	if ss := sessionFrom(r); ss != nil {
		return ss.Actor
	}
	return nil
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.isHTTPS(r),
		SameSite: http.SameSiteLaxMode, Expires: expires,
	})
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

// startSession signs a mailbox in and sets the cookie.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, mb *store.Mailbox) error {
	tok := util.RandomToken(32)
	now := time.Now()
	ws := &store.WebSession{
		ID: tokenHash(tok), MailboxID: mb.ID, CreatedAt: now.Unix(), ExpiresAt: now.Add(sessionTTL).Unix(),
		IP: s.clientIP(r).String(), UserAgent: truncate(r.UserAgent(), 200),
	}
	if err := s.App.Store.CreateWebSession(r.Context(), ws); err != nil {
		return err
	}
	s.setCookie(w, r, sessionCookie, tok, now.Add(sessionTTL))
	if _, err := r.Cookie(returnCookie); err == nil {
		clearCookie(w, returnCookie)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// lookupSession resolves a cookie value. An admin's visit to another
// mailbox only lasts while the admin is still an active admin; the
// mailbox itself may be disabled (that is often why it is opened).
func (s *Server) lookupSession(ctx context.Context, tok string) *session {
	if tok == "" {
		return nil
	}
	ws, err := s.App.Store.WebSessionByID(ctx, tokenHash(tok))
	if err != nil {
		return nil
	}
	mb, err := s.App.Store.MailboxByID(ctx, ws.MailboxID)
	if err != nil {
		return nil
	}
	ss := &session{ID: ws.ID, User: mb, ExpiresAt: ws.ExpiresAt}
	if ws.ActorID != 0 {
		actor, err := s.App.Store.MailboxByID(ctx, ws.ActorID)
		if err != nil || !actor.Active || !actor.IsAdmin() {
			return nil
		}
		ss.Actor = actor
		return ss
	}
	if !mb.Active {
		return nil
	}
	// Slide the expiry once a day.
	if time.Until(time.Unix(ws.ExpiresAt, 0)) < sessionTTL-24*time.Hour {
		ss.ExpiresAt = time.Now().Add(sessionTTL).Unix()
		s.App.Store.ExtendWebSession(ctx, ws.ID, ss.ExpiresAt)
	}
	return ss
}

func (s *Server) currentSession(r *http.Request) *session {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	return s.lookupSession(r.Context(), c.Value)
}

// currentUser returns the signed-in mailbox, or nil.
func (s *Server) currentUser(r *http.Request) *store.Mailbox {
	if ss := s.currentSession(r); ss != nil {
		return ss.User
	}
	return nil
}

func (s *Server) requireUser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ss := s.currentSession(r)
		if ss == nil {
			writeError(w, http.StatusUnauthorized, "请先登录")
			return
		}
		ctx := context.WithValue(r.Context(), userKey, ss.User)
		ctx = context.WithValue(ctx, sessKey, ss)
		h(w, r.WithContext(ctx))
	}
}

// requireOwner is requireUser for the account's own settings, which an
// admin inside the mailbox may not change.
func (s *Server) requireOwner(h http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if actorFrom(r) != nil {
			writeError(w, http.StatusForbidden, "管理员进入别人的邮箱时，不能修改对方的账户设置")
			return
		}
		h(w, r)
	})
}

func (s *Server) requireAdmin(h http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if actorFrom(r) != nil {
			writeError(w, http.StatusForbidden, "你正在别人的邮箱里，请先返回管理后台")
			return
		}
		if !userFrom(r).IsAdmin() {
			writeError(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		h(w, r)
	})
}

// ticket is a short-lived signed token for the second login step.
func (s *Server) makeTicket(mailboxID int64) string {
	exp := time.Now().Add(5 * time.Minute).Unix()
	payload := fmt.Sprintf("%d.%d", mailboxID, exp)
	mac := hmac.New(sha256.New, []byte(s.App.Store.Get(store.KeySecret)))
	mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) checkTicket(t string) (int64, bool) {
	parts := strings.Split(t, ".")
	if len(parts) != 3 {
		return 0, false
	}
	payload := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(s.App.Store.Get(store.KeySecret)))
	mac.Write([]byte(payload))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		return 0, false
	}
	exp, _ := strconv.ParseInt(parts[1], 10, 64)
	if time.Now().Unix() > exp {
		return 0, false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	return id, err == nil
}

func (s *Server) authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/totp", s.handleLoginTOTP)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/auth/leave", s.handleLeaveMailbox)
	mux.HandleFunc("GET /api/me", s.handleMe)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	mb, err := s.App.Auth.Authenticate(r.Context(), auth.ProtoWeb, s.clientIP(r), in.Email, in.Password)
	switch {
	case errors.Is(err, auth.ErrBanned):
		writeError(w, http.StatusTooManyRequests, "登录失败次数太多，请稍后再试")
		return
	case err != nil:
		writeError(w, http.StatusUnauthorized, "邮箱地址或密码不对")
		return
	}
	if mb.TOTPEnabled {
		writeJSON(w, map[string]any{"totp_required": true, "ticket": s.makeTicket(mb.ID)})
		return
	}
	if err := s.startSession(w, r, mb); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleLoginTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ip := s.clientIP(r)
	if s.App.Limiter.Banned(ip) {
		writeError(w, http.StatusTooManyRequests, "登录失败次数太多，请稍后再试")
		return
	}
	id, ok := s.checkTicket(in.Ticket)
	if !ok {
		writeError(w, http.StatusUnauthorized, "登录已过期，请重新输入密码")
		return
	}
	mb, err := s.App.Store.MailboxByID(r.Context(), id)
	if err != nil || !mb.Active || !auth.CheckTOTP(mb.TOTPSecret, strings.TrimSpace(in.Code)) {
		s.App.Limiter.Fail(ip, "web two-step code failed")
		writeError(w, http.StatusUnauthorized, "验证码不对")
		return
	}
	s.App.Limiter.Success(ip)
	if err := s.startSession(w, r, mb); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	ss := s.currentSession(r)
	if ss != nil && ss.Actor != nil {
		s.auditSession(r, ss, store.AuditLeave, "退出登录")
	}
	for _, name := range []string{sessionCookie, returnCookie} {
		if c, err := r.Cookie(name); err == nil {
			s.App.Store.DeleteWebSession(r.Context(), tokenHash(c.Value))
			clearCookie(w, name)
		}
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleMe describes the signed-in account. When an admin's visit to
// another mailbox has run out, the admin's own session comes back here.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	ss := s.currentSession(r)
	if ss == nil {
		ss = s.restoreAdmin(w, r)
	}
	if ss == nil {
		writeError(w, http.StatusUnauthorized, "请先登录")
		return
	}
	mb := ss.User
	out := map[string]any{
		"id": mb.ID, "address": mb.Address(), "display_name": mb.DisplayName, "role": mb.Role,
		"is_admin": mb.IsAdmin() && ss.Actor == nil, "totp_enabled": mb.TOTPEnabled,
		"quota_bytes": mb.QuotaBytes, "used_bytes": mb.UsedBytes, "active": mb.Active,
		"impersonation": nil,
	}
	if ss.Actor != nil {
		out["impersonation"] = map[string]any{
			"actor": ss.Actor.Address(), "actor_name": ss.Actor.DisplayName, "expires_at": ss.ExpiresAt,
		}
	}
	writeJSON(w, out)
}
