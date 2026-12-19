package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"burrow/internal/app"
	"burrow/internal/auth"
	"burrow/internal/cloudflare"
	"burrow/internal/dnscheck"
	"burrow/internal/store"
	"burrow/internal/util"
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	a := s.requireAdmin
	mux.HandleFunc("GET /api/admin/overview", a(s.handleOverview))

	mux.HandleFunc("GET /api/admin/domains", a(s.handleDomains))
	mux.HandleFunc("POST /api/admin/domains", a(s.handleDomainCreate))
	mux.HandleFunc("PATCH /api/admin/domains/{id}", a(s.handleDomainUpdate))
	mux.HandleFunc("DELETE /api/admin/domains/{id}", a(s.handleDomainDelete))
	mux.HandleFunc("GET /api/admin/domains/{id}/dns", a(s.handleDomainDNS))
	mux.HandleFunc("POST /api/admin/domains/{id}/cloudflare", a(s.handleDomainCloudflare))
	mux.HandleFunc("POST /api/admin/domains/{id}/dkim", a(s.handleDomainDKIM))

	mux.HandleFunc("GET /api/admin/mailboxes", a(s.handleMailboxes))
	mux.HandleFunc("POST /api/admin/mailboxes", a(s.handleMailboxCreate))
	mux.HandleFunc("PATCH /api/admin/mailboxes/{id}", a(s.handleMailboxUpdate))
	mux.HandleFunc("DELETE /api/admin/mailboxes/{id}", a(s.handleMailboxDelete))
	mux.HandleFunc("POST /api/admin/mailboxes/{id}/password", a(s.handleMailboxPassword))
	mux.HandleFunc("POST /api/admin/mailboxes/{id}/reset-2fa", a(s.handleMailboxReset2FA))

	mux.HandleFunc("GET /api/admin/aliases", a(s.handleAliases))
	mux.HandleFunc("POST /api/admin/aliases", a(s.handleAliasCreate))
	mux.HandleFunc("PATCH /api/admin/aliases/{id}", a(s.handleAliasUpdate))
	mux.HandleFunc("DELETE /api/admin/aliases/{id}", a(s.handleAliasDelete))

	mux.HandleFunc("GET /api/admin/queue", a(s.handleQueue))
	mux.HandleFunc("POST /api/admin/queue/{id}/retry", a(s.handleQueueRetry))
	mux.HandleFunc("DELETE /api/admin/queue/{id}", a(s.handleQueueDelete))

	mux.HandleFunc("GET /api/admin/events", a(s.handleEvents))
	mux.HandleFunc("GET /api/admin/security", a(s.handleSecurity))
	mux.HandleFunc("POST /api/admin/security/unban", a(s.handleUnban))

	mux.HandleFunc("GET /api/admin/settings", a(s.handleSettings))
	mux.HandleFunc("PUT /api/admin/settings", a(s.handleSettingsUpdate))
	mux.HandleFunc("GET /api/admin/system", a(s.handleSystem))
	mux.HandleFunc("POST /api/admin/system/env", a(s.handleSystemEnv))
	mux.HandleFunc("POST /api/admin/system/certs/retry", a(s.handleCertsRetry))
	mux.HandleFunc("POST /api/admin/system/postgres", a(s.handlePostgres))
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

// ---- overview ----

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st := s.App.Store
	domains, _ := st.ListDomains(ctx)
	mbs, _ := st.ListMailboxes(ctx, 0)
	aliases, _ := st.ListAliases(ctx, 0)
	var used int64
	for _, m := range mbs {
		used += m.UsedBytes
	}
	day := time.Now().Add(-24 * time.Hour).Unix()
	recent, _ := st.ListEvents(ctx, store.EventFilter{Limit: 8})
	writeJSON(w, map[string]any{
		"domains":    len(domains),
		"mailboxes":  len(mbs),
		"aliases":    len(aliases),
		"used_bytes": used,
		"queue":      st.QueueCounts(ctx),
		"certs":      s.App.TLS.Status(),
		"warnings":   st.CountEventsSince(ctx, "warn", day),
		"errors":     st.CountEventsSince(ctx, "error", day),
		"bans":       len(s.App.Limiter.Bans()),
		"recent":     recent,
		"mail_host":  st.MailHost(),
		"web_host":   st.WebHost(),
		"version":    app.Version,
		"uptime":     int64(time.Since(s.App.Started).Seconds()),
		// Set when mail servers connect from a private address, i.e.
		// Docker hides their real address.
		"hidden_clients": s.App.Watch.Report(),
	})
}

// ---- domains ----

func (s *Server) handleDomains(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.Store.ListDomains(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	primary := s.App.Store.Get(store.KeyPrimaryDomain)
	out := make([]map[string]any, 0, len(list))
	for _, d := range list {
		out = append(out, map[string]any{
			"id": d.ID, "name": d.Name, "active": d.Active, "catchall": d.CatchAll,
			"mailboxes": d.Mailboxes, "aliases": d.Aliases, "created_at": d.CreatedAt,
			"primary": d.Name == primary, "dkim_selector": d.DKIMSelector,
		})
	}
	writeJSON(w, out)
}

func (s *Server) handleDomainCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	d, err := s.App.AddDomain(ctx, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The standard addresses go to whoever added the domain.
	me := userFrom(r).Address()
	for _, special := range []string{"postmaster", "abuse"} {
		s.App.CreateAlias(ctx, special+"@"+d.Name, []string{me})
	}
	writeJSON(w, map[string]any{"id": d.ID, "name": d.Name})
}

func (s *Server) handleDomainUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := s.App.Store.DomainByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Active   *bool   `json:"active"`
		CatchAll *string `json:"catchall"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Active != nil {
		d.Active = *in.Active
	}
	if in.CatchAll != nil {
		c := strings.TrimSpace(*in.CatchAll)
		if c != "" {
			n, err := util.NormalizeAddress(c)
			if err != nil {
				writeError(w, http.StatusBadRequest, "catch-all 目标地址格式不对")
				return
			}
			c = n
		}
		d.CatchAll = c
	}
	if err := s.App.Store.UpdateDomain(ctx, d); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleDomainDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := s.App.Store.DomainByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if d.Name == s.App.Store.Get(store.KeyPrimaryDomain) {
		writeError(w, http.StatusBadRequest, "主域名不能删除。如需更换，请先在设置里改主机名。")
		return
	}
	if err := s.App.DeleteDomain(ctx, d.ID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleDomainDNS(w http.ResponseWriter, r *http.Request) {
	d, err := s.App.Store.DomainByID(r.Context(), pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	p := s.App.DNSParams(d)
	var recs []dnscheck.Record
	if r.URL.Query().Get("check") == "0" {
		recs = dnscheck.Expected(p)
	} else {
		recs = dnscheck.CheckAll(r.Context(), s.App.Resolver, p)
	}
	resp := dnsResponse(recs)
	resp["domain"] = d.Name
	resp["cf_token_set"] = s.App.Store.Get(store.KeyCFToken) != ""
	writeJSON(w, resp)
}

func (s *Server) handleDomainCloudflare(w http.ResponseWriter, r *http.Request) {
	d, err := s.App.Store.DomainByID(r.Context(), pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	readJSON(r, &in)
	results, recs, err := s.applyCloudflare(r, in.Token, d.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	resp := dnsResponse(recs)
	resp["results"] = results
	writeJSON(w, resp)
}

func (s *Server) handleDomainDKIM(w http.ResponseWriter, r *http.Request) {
	d, err := s.App.RotateDKIM(r.Context(), pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "selector": d.DKIMSelector})
}

// ---- mailboxes ----

func mailboxJSON(m *store.Mailbox) map[string]any {
	return map[string]any{
		"id": m.ID, "address": m.Address(), "domain_id": m.DomainID, "display_name": m.DisplayName,
		"role": m.Role, "quota_bytes": m.QuotaBytes, "used_bytes": m.UsedBytes, "active": m.Active,
		"totp_enabled": m.TOTPEnabled, "created_at": m.CreatedAt,
	}
}

func (s *Server) handleMailboxes(w http.ResponseWriter, r *http.Request) {
	domainID, _ := strconv.ParseInt(r.URL.Query().Get("domain"), 10, 64)
	list, err := s.App.Store.ListMailboxes(r.Context(), domainID)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		out = append(out, mailboxJSON(m))
	}
	writeJSON(w, out)
}

func (s *Server) handleMailboxCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address     string `json:"address"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		QuotaMB     int64  `json:"quota_mb"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	generated := ""
	if in.Password == "" {
		generated = util.RandomPassword(4)
		in.Password = generated
	}
	mb, err := s.App.CreateMailbox(r.Context(), app.CreateMailboxInput{
		Address: in.Address, Password: in.Password, DisplayName: in.DisplayName, Role: in.Role, QuotaBytes: in.QuotaMB << 20,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	out := mailboxJSON(mb)
	if generated != "" {
		out["password"] = generated
	}
	writeJSON(w, out)
}

func (s *Server) handleMailboxUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb, err := s.App.Store.MailboxByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		DisplayName *string `json:"display_name"`
		Role        *string `json:"role"`
		QuotaMB     *int64  `json:"quota_mb"`
		Active      *bool   `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	wasAdmin := mb.IsAdmin() && mb.Active
	if in.DisplayName != nil {
		mb.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.Role != nil && (*in.Role == store.RoleAdmin || *in.Role == store.RoleUser) {
		mb.Role = *in.Role
	}
	if in.QuotaMB != nil && *in.QuotaMB >= 0 {
		mb.QuotaBytes = *in.QuotaMB << 20
	}
	if in.Active != nil {
		mb.Active = *in.Active
	}
	if wasAdmin && !(mb.IsAdmin() && mb.Active) {
		if n, _ := s.App.Store.CountAdmins(ctx); n <= 1 {
			writeError(w, http.StatusBadRequest, app.ErrLastAdmin.Error())
			return
		}
	}
	if err := s.App.Store.UpdateMailbox(ctx, mb); err != nil {
		writeErr(w, err)
		return
	}
	if !mb.Active {
		s.App.Store.DeleteWebSessionsFor(ctx, mb.ID)
	}
	if wasAdmin && !(mb.IsAdmin() && mb.Active) {
		s.App.Store.DeleteActorSessions(ctx, mb.ID)
	}
	writeJSON(w, mailboxJSON(mb))
}

func (s *Server) handleMailboxDelete(w http.ResponseWriter, r *http.Request) {
	if pathID(r) == userFrom(r).ID {
		writeError(w, http.StatusBadRequest, "不能删除自己正在使用的邮箱")
		return
	}
	if err := s.App.DeleteMailbox(r.Context(), pathID(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMailboxPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb, err := s.App.Store.MailboxByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	readJSON(r, &in)
	generated := ""
	if in.Password == "" {
		generated = util.RandomPassword(4)
		in.Password = generated
	}
	if err := auth.CheckStrength(in.Password); err != nil {
		writeError(w, http.StatusBadRequest, "密码至少 10 个字符")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.Store.SetPassword(ctx, mb.ID, hash); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Store.DeleteWebSessionsFor(ctx, mb.ID)
	s.App.Events.Info("auth", "管理员 %s 重置了 %s 的密码", userFrom(r).Address(), mb.Address())
	writeJSON(w, map[string]any{"ok": true, "password": generated})
}

func (s *Server) handleMailboxReset2FA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mb, err := s.App.Store.MailboxByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.Store.SetTOTP(ctx, mb.ID, "", false); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("auth", "管理员 %s 关闭了 %s 的两步验证", userFrom(r).Address(), mb.Address())
	writeJSON(w, map[string]any{"ok": true})
}

// ---- aliases ----

func (s *Server) handleAliases(w http.ResponseWriter, r *http.Request) {
	domainID, _ := strconv.ParseInt(r.URL.Query().Get("domain"), 10, 64)
	list, err := s.App.Store.ListAliases(r.Context(), domainID)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, map[string]any{
			"id": a.ID, "address": a.Address(), "domain_id": a.DomainID, "destinations": a.Destinations,
			"active": a.Active, "created_at": a.CreatedAt,
		})
	}
	writeJSON(w, out)
}

func (s *Server) handleAliasCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address      string   `json:"address"`
		Destinations []string `json:"destinations"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	al, err := s.App.CreateAlias(r.Context(), in.Address, in.Destinations)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": al.ID, "address": al.Address()})
}

func (s *Server) handleAliasUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	al, err := s.App.Store.AliasByID(ctx, pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Destinations []string `json:"destinations"`
		Active       *bool    `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Destinations != nil {
		clean, err := app.CleanDests(in.Destinations)
		if err != nil {
			writeErr(w, err)
			return
		}
		al.Destinations = clean
	}
	if in.Active != nil {
		al.Active = *in.Active
	}
	if err := s.App.Store.UpdateAlias(ctx, al); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAliasDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.App.Store.DeleteAlias(r.Context(), pathID(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- queue ----

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.Store.ListQueue(r.Context(), r.URL.Query().Get("status"), 500)
	if err != nil {
		writeErr(w, err)
		return
	}
	if list == nil {
		list = []*store.QueueItem{}
	}
	writeJSON(w, map[string]any{"items": list, "counts": s.App.Store.QueueCounts(r.Context())})
}

func (s *Server) handleQueueRetry(w http.ResponseWriter, r *http.Request) {
	if err := s.App.Store.RetryQueueItem(r.Context(), pathID(r)); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Queue.Kick()
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleQueueDelete(w http.ResponseWriter, r *http.Request) {
	blob, orphan, err := s.App.Store.DeleteQueueItem(r.Context(), pathID(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if orphan {
		s.App.Queue.RemoveBlob(blob)
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- events and security ----

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := s.App.Store.ListEvents(r.Context(), store.EventFilter{
		Category: q.Get("category"), Level: q.Get("level"), Search: q.Get("q"), BeforeID: before, Limit: limit,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	if list == nil {
		list = []*store.Event{}
	}
	writeJSON(w, list)
}

func (s *Server) handleSecurity(w http.ResponseWriter, r *http.Request) {
	bans := s.App.Limiter.Bans()
	if bans == nil {
		bans = []auth.Ban{}
	}
	writeJSON(w, map[string]any{
		"bans":          bans,
		"ban_threshold": s.App.Store.GetInt(store.KeyBanThreshold, 10),
		"ban_minutes":   s.App.Store.GetInt(store.KeyBanMinutes, 30),
	})
}

func (s *Server) handleUnban(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IP string `json:"ip"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Limiter.Unban(in.IP)
	s.App.Events.Info("auth", "管理员 %s 解除了对 %s 的封禁", userFrom(r).Address(), in.IP)
	writeJSON(w, map[string]any{"ok": true})
}

// ---- settings and system ----

func maskToken(t string) string {
	if len(t) <= 8 {
		if t == "" {
			return ""
		}
		return "••••"
	}
	return t[:4] + "••••" + t[len(t)-4:]
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	st := s.App.Store
	acme := st.Get(store.KeyACMECA)
	if acme == "" {
		acme = "production"
	}
	writeJSON(w, map[string]any{
		"primary_domain":    st.Get(store.KeyPrimaryDomain),
		"mail_host":         st.MailHost(),
		"web_host":          st.WebHost(),
		"mail_host_aliases": strings.Join(st.MailHostAliases(), ", "),
		"acme_ca":           acme,
		"acme_email":        st.Get(store.KeyACMEEmail),
		"cf_token":          maskToken(st.Get(store.KeyCFToken)),
		"max_message_mb":    st.GetInt(store.KeyMaxMessageMB, 50),
		"default_quota_mb":  st.GetInt(store.KeyDefaultQuota, 0),
		"ban_threshold":     st.GetInt(store.KeyBanThreshold, 10),
		"ban_minutes":       st.GetInt(store.KeyBanMinutes, 30),
		"ipv4":              st.Get(store.KeyPublicIPv4),
		"ipv6":              st.Get(store.KeyPublicIPv6),
		"outbound_ipv6":     st.GetBool(store.KeyOutboundIPv6),
		"db_driver":         s.App.DB.Dialect().String(),
		"proxy_mode":        st.ProxyMode(),
		"trusted_proxies":   st.TrustedProxies(),
		"show_admin_access": !st.GetBool(store.KeyHideAdminAccess),
	})
}

func (s *Server) handleSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MailHost        *string `json:"mail_host"`
		WebHost         *string `json:"web_host"`
		MailAliases     *string `json:"mail_host_aliases"`
		ACMECA          *string `json:"acme_ca"`
		ACMEEmail       *string `json:"acme_email"`
		CFToken         *string `json:"cf_token"`
		MaxMessageMB    *int    `json:"max_message_mb"`
		DefaultQuotaMB  *int    `json:"default_quota_mb"`
		BanThreshold    *int    `json:"ban_threshold"`
		BanMinutes      *int    `json:"ban_minutes"`
		IPv4            *string `json:"ipv4"`
		IPv6            *string `json:"ipv6"`
		OutboundIPv6    *bool   `json:"outbound_ipv6"`
		ProxyMode       *string `json:"proxy_mode"`
		TrustedProxies  *string `json:"trusted_proxies"`
		ShowAdminAccess *bool   `json:"show_admin_access"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	kv := map[string]string{}
	host := func(v *string, key, label string) bool {
		if v == nil {
			return true
		}
		n, err := util.NormalizeDomain(*v)
		if err != nil {
			writeError(w, http.StatusBadRequest, label+"格式不对")
			return false
		}
		kv[key] = n
		return true
	}
	if !host(in.MailHost, store.KeyMailHost, "邮件主机名") || !host(in.WebHost, store.KeyWebHost, "网页主机名") {
		return
	}
	if in.MailAliases != nil {
		mailHost, webHost := s.App.Store.MailHost(), s.App.Store.WebHost()
		if v, ok := kv[store.KeyMailHost]; ok {
			mailHost = v
		}
		if v, ok := kv[store.KeyWebHost]; ok {
			webHost = v
		}
		var list []string
		for _, h := range strings.FieldsFunc(*in.MailAliases, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\n' || r == ';' }) {
			n, err := util.NormalizeDomain(h)
			if err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("旧的邮件主机名 %q 格式不对", h))
				return
			}
			if n == mailHost || slices.Contains(list, n) {
				continue
			}
			if n == webHost {
				writeError(w, http.StatusBadRequest, "旧的邮件主机名不能和网页主机名相同")
				return
			}
			list = append(list, n)
		}
		if len(list) > 10 {
			writeError(w, http.StatusBadRequest, "旧的邮件主机名最多 10 个")
			return
		}
		kv[store.KeyMailHostAliases] = strings.Join(list, ",")
	}
	if in.ACMECA != nil {
		if *in.ACMECA != "production" && *in.ACMECA != "staging" {
			writeError(w, http.StatusBadRequest, "证书颁发机构只能是 production 或 staging")
			return
		}
		kv[store.KeyACMECA] = *in.ACMECA
	}
	if in.ACMEEmail != nil {
		e := strings.TrimSpace(*in.ACMEEmail)
		if e != "" {
			if _, err := util.NormalizeAddress(e); err != nil {
				writeError(w, http.StatusBadRequest, "证书联系邮箱格式不对")
				return
			}
		}
		kv[store.KeyACMEEmail] = e
	}
	if in.CFToken != nil && !strings.Contains(*in.CFToken, "••••") {
		tok := strings.TrimSpace(*in.CFToken)
		if dom := s.App.Store.Get(store.KeyPrimaryDomain); tok != "" && dom != "" {
			// Catch a wrong token now rather than at the next
			// certificate renewal.
			cf := cloudflare.New(tok)
			cf.Base = s.CloudflareAPI
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			_, err := cf.Check(ctx, dom)
			cancel()
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		kv[store.KeyCFToken] = tok
	}
	num := func(v *int, key string, min, max int, label string) bool {
		if v == nil {
			return true
		}
		if *v < min || *v > max {
			writeError(w, http.StatusBadRequest, label+"超出范围")
			return false
		}
		kv[key] = strconv.Itoa(*v)
		return true
	}
	if !num(in.MaxMessageMB, store.KeyMaxMessageMB, 1, 200, "最大邮件大小") ||
		!num(in.DefaultQuotaMB, store.KeyDefaultQuota, 0, 10_000_000, "默认配额") ||
		!num(in.BanThreshold, store.KeyBanThreshold, 3, 1000, "失败次数") ||
		!num(in.BanMinutes, store.KeyBanMinutes, 1, 100_000, "封禁时长") {
		return
	}
	if in.IPv4 != nil {
		if ip := net.ParseIP(*in.IPv4); ip == nil || ip.To4() == nil {
			writeError(w, http.StatusBadRequest, "IPv4 地址格式不对")
			return
		}
		kv[store.KeyPublicIPv4] = *in.IPv4
	}
	if in.IPv6 != nil {
		if *in.IPv6 != "" {
			if ip := net.ParseIP(*in.IPv6); ip == nil || ip.To4() != nil {
				writeError(w, http.StatusBadRequest, "IPv6 地址格式不对")
				return
			}
		}
		kv[store.KeyPublicIPv6] = *in.IPv6
		if *in.IPv6 == "" {
			// Without an IPv6 address there is nothing to send from.
			kv[store.KeyOutboundIPv6] = ""
		}
	}
	if in.OutboundIPv6 != nil {
		switch on, was := *in.OutboundIPv6, s.App.Store.GetBool(store.KeyOutboundIPv6); {
		case on && !was:
			if v6, ok := kv[store.KeyPublicIPv6]; (ok && v6 == "") || (!ok && s.App.Store.Get(store.KeyPublicIPv6) == "") {
				writeError(w, http.StatusBadRequest, "要用 IPv6 发信，先填写服务器的公网 IPv6 地址")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			err := s.App.VerifyIPv6Sending(ctx)
			cancel()
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			kv[store.KeyOutboundIPv6] = "1"
		case !on:
			kv[store.KeyOutboundIPv6] = ""
		}
	}
	if in.ShowAdminAccess != nil {
		kv[store.KeyHideAdminAccess] = ""
		if !*in.ShowAdminAccess {
			kv[store.KeyHideAdminAccess] = "1"
		}
	}
	if err := proxySettings(in.ProxyMode, in.TrustedProxies, kv); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.App.Store.SetMany(r.Context(), kv); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("system", "管理员 %s 修改了设置", userFrom(r).Address())
	s.handleSettings(w, r)
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	writeJSON(w, map[string]any{
		"version":    app.Version,
		"go":         runtime.Version(),
		"uptime":     int64(time.Since(s.App.Started).Seconds()),
		"db_driver":  s.App.DB.Dialect().String(),
		"certs":      s.App.TLS.Status(),
		"env":        s.App.LastEnvironmentChecks(),
		"memory_mb":  mem.Sys >> 20,
		"goroutines": runtime.NumGoroutine(),
	})
}

func (s *Server) handleSystemEnv(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"checks": s.App.EnvironmentChecks(r.Context())})
}

func (s *Server) handleCertsRetry(w http.ResponseWriter, r *http.Request) {
	s.App.RetryCerts(r.Context())
	writeJSON(w, map[string]any{"certs": s.App.TLS.Status()})
}

func (s *Server) handlePostgres(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DSN string `json:"dsn"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.SwitchToPostgres(r.Context(), in.DSN); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "restarting": true})
}
