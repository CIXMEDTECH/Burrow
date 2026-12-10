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
)

type ctxKey int

const userKey ctxKey = 1

func userFrom(r *http.Request) *store.Mailbox {
	mb, _ := r.Context().Value(userKey).(*store.Mailbox)
	return mb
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
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, Secure: s.isHTTPS(r),
		SameSite: http.SameSiteLaxMode, Expires: now.Add(sessionTTL),
	})
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// currentUser returns the signed-in mailbox, or nil.
func (s *Server) currentUser(r *http.Request) *store.Mailbox {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	ws, err := s.App.Store.WebSessionByID(r.Context(), tokenHash(c.Value))
	if err != nil {
		return nil
	}
	mb, err := s.App.Store.MailboxByID(r.Context(), ws.MailboxID)
	if err != nil || !mb.Active {
		return nil
	}
	// Slide the expiry once a day.
	if time.Until(time.Unix(ws.ExpiresAt, 0)) < sessionTTL-24*time.Hour {
		s.App.Store.ExtendWebSession(r.Context(), ws.ID, time.Now().Add(sessionTTL).Unix())
	}
	return mb
}

func (s *Server) requireUser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mb := s.currentUser(r)
		if mb == nil {
			writeError(w, http.StatusUnauthorized, "请先登录")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), userKey, mb)))
	}
}

func (s *Server) requireAdmin(h http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("GET /api/me", s.requireUser(s.handleMe))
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
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.App.Store.DeleteWebSession(r.Context(), tokenHash(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	writeJSON(w, map[string]any{
		"id": mb.ID, "address": mb.Address(), "display_name": mb.DisplayName, "role": mb.Role,
		"is_admin": mb.IsAdmin(), "totp_enabled": mb.TOTPEnabled,
		"quota_bytes": mb.QuotaBytes, "used_bytes": mb.UsedBytes,
	})
}
