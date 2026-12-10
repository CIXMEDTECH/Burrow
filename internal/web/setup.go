package web

import (
	"net"
	"net/http"
	"strconv"

	"burrow/internal/cloudflare"
	"burrow/internal/dnscheck"
	"burrow/internal/store"
	"burrow/internal/util"
)

func (s *Server) setupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup/state", s.requireSetup(s.handleSetupState))
	mux.HandleFunc("POST /api/setup/env", s.requireSetup(s.handleSetupEnv))
	mux.HandleFunc("POST /api/setup/ip", s.requireSetup(s.handleSetupIP))
	mux.HandleFunc("POST /api/setup/domain", s.requireSetup(s.handleSetupDomain))
	mux.HandleFunc("POST /api/setup/database", s.requireSetup(s.handleSetupDatabase))
	mux.HandleFunc("GET /api/setup/dns", s.requireSetup(s.handleSetupDNS))
	mux.HandleFunc("POST /api/setup/cloudflare", s.requireSetup(s.handleSetupCloudflare))
	mux.HandleFunc("POST /api/setup/certs", s.requireSetup(s.handleSetupCertsStart))
	mux.HandleFunc("GET /api/setup/certs", s.requireSetup(s.handleSetupCerts))
	mux.HandleFunc("POST /api/setup/admin", s.requireSetup(s.handleSetupAdmin))
}

// requireSetup allows a request only while setup is unfinished and only
// with the one-time token printed in the container log.
func (s *Server) requireSetup(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st := s.App.Store
		if st.SetupDone() {
			writeError(w, http.StatusGone, "已经完成初始配置，请直接登录")
			return
		}
		ip := s.clientIP(r)
		if s.App.Limiter.Banned(ip) {
			writeError(w, http.StatusTooManyRequests, "尝试次数太多，请稍后再试")
			return
		}
		if !constantEq(r.Header.Get("X-Setup-Token"), st.Get(store.KeySetupToken)) {
			s.App.Limiter.Fail(ip, "wrong setup token")
			writeError(w, http.StatusUnauthorized, "设置链接无效。请用 docker compose logs burrow 查看最新的设置链接。")
			return
		}
		h(w, r)
	}
}

func (s *Server) setStep(r *http.Request, step int) {
	if cur := s.App.Store.GetInt(store.KeySetupStep, 1); step > cur {
		s.App.Store.Set(r.Context(), store.KeySetupStep, strconv.Itoa(step))
	}
}

func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request) {
	st := s.App.Store
	v4, v6 := s.App.PublicIPs()
	writeJSON(w, map[string]any{
		"step":            st.GetInt(store.KeySetupStep, 1),
		"domain":          st.Get(store.KeyPrimaryDomain),
		"mail_host":       st.MailHost(),
		"web_host":        st.WebHost(),
		"ipv4":            ipString(v4),
		"ipv6":            ipString(v6),
		"db_driver":       s.App.DB.Dialect().String(),
		"cf_token_set":    st.Get(store.KeyCFToken) != "",
		"acme_ca":         st.Get(store.KeyACMECA),
		"env":             s.App.LastEnvironmentChecks(),
		"https":           s.isHTTPS(r),
		"request_host":    hostOnly(r.Host),
		"proxy_mode":      st.ProxyMode(),
		"trusted_proxies": st.TrustedProxies(),
	})
}

func ipString(ip net.IP) string {
	if ip == nil {
		return ""
	}
	return ip.String()
}

func (s *Server) handleSetupEnv(w http.ResponseWriter, r *http.Request) {
	checks := s.App.EnvironmentChecks(r.Context())
	v4, v6 := s.App.PublicIPs()
	s.setStep(r, 2)
	writeJSON(w, map[string]any{"checks": checks, "ipv4": ipString(v4), "ipv6": ipString(v6)})
}

func (s *Server) handleSetupIP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IPv4 string `json:"ipv4"`
		IPv6 string `json:"ipv6"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	kv := map[string]string{}
	if in.IPv4 != "" {
		ip := net.ParseIP(in.IPv4)
		if ip == nil || ip.To4() == nil {
			writeError(w, http.StatusBadRequest, "IPv4 地址格式不对")
			return
		}
		kv[store.KeyPublicIPv4] = ip.String()
	}
	if in.IPv6 != "" {
		ip := net.ParseIP(in.IPv6)
		if ip == nil || ip.To4() != nil {
			writeError(w, http.StatusBadRequest, "IPv6 地址格式不对")
			return
		}
		kv[store.KeyPublicIPv6] = ip.String()
	} else {
		kv[store.KeyPublicIPv6] = ""
		kv[store.KeyOutboundIPv6] = ""
	}
	if err := s.App.Store.SetMany(r.Context(), kv); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleSetupDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain         string  `json:"domain"`
		MailHost       string  `json:"mail_host"`
		WebHost        string  `json:"web_host"`
		ProxyMode      *string `json:"proxy_mode"`
		TrustedProxies *string `json:"trusted_proxies"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	dom, err := util.NormalizeDomain(in.Domain)
	if err != nil {
		writeError(w, http.StatusBadRequest, "域名格式不对，例如 example.com")
		return
	}
	mailHost, webHost := "mail."+dom, "mailbox."+dom
	if in.MailHost != "" {
		if mailHost, err = util.NormalizeDomain(in.MailHost); err != nil {
			writeError(w, http.StatusBadRequest, "邮件主机名格式不对")
			return
		}
	}
	if in.WebHost != "" {
		if webHost, err = util.NormalizeDomain(in.WebHost); err != nil {
			writeError(w, http.StatusBadRequest, "网页主机名格式不对")
			return
		}
	}
	kv := map[string]string{store.KeyPrimaryDomain: dom, store.KeyMailHost: mailHost, store.KeyWebHost: webHost}
	if err := proxySettings(in.ProxyMode, in.TrustedProxies, kv); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	st := s.App.Store
	if old := st.Get(store.KeyPrimaryDomain); old != "" && old != dom {
		if d, err := st.DomainByName(ctx, old); err == nil && d.Mailboxes == 0 {
			if mbs, _ := st.ListMailboxes(ctx, d.ID); len(mbs) == 0 {
				st.DeleteDomain(ctx, d.ID)
			}
		}
	}
	if _, err := st.DomainByName(ctx, dom); err != nil {
		if _, err := s.App.AddDomain(ctx, dom); err != nil {
			writeErr(w, err)
			return
		}
	}
	if err := st.SetMany(ctx, kv); err != nil {
		writeErr(w, err)
		return
	}
	s.setStep(r, 3)
	writeJSON(w, map[string]any{"domain": dom, "mail_host": mailHost, "web_host": webHost})
}

func (s *Server) handleSetupDatabase(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) primaryRecords(r *http.Request, live bool) ([]dnscheck.Record, error) {
	d, err := s.App.Store.DomainByName(r.Context(), s.App.Store.Get(store.KeyPrimaryDomain))
	if err != nil {
		return nil, err
	}
	p := s.App.DNSParams(d)
	if !live {
		return dnscheck.Expected(p), nil
	}
	return dnscheck.CheckAll(r.Context(), s.App.Resolver, p), nil
}

func dnsResponse(recs []dnscheck.Record) map[string]any {
	ok, problems, _ := dnscheck.Summary(recs)
	ready := true
	for _, r := range recs {
		if r.Required && r.Status != "ok" && r.Status != "warn" {
			ready = false
		}
	}
	return map[string]any{"records": recs, "ok": ok, "problems": problems, "ready": ready}
}

func (s *Server) handleSetupDNS(w http.ResponseWriter, r *http.Request) {
	recs, err := s.primaryRecords(r, r.URL.Query().Get("check") != "0")
	if err != nil {
		writeError(w, http.StatusBadRequest, "请先填写域名")
		return
	}
	writeJSON(w, dnsResponse(recs))
}

func (s *Server) handleSetupCloudflare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	results, recs, err := s.applyCloudflare(r, in.Token, s.App.Store.Get(store.KeyPrimaryDomain))
	if err != nil {
		writeErr(w, err)
		return
	}
	resp := dnsResponse(recs)
	resp["results"] = results
	writeJSON(w, resp)
}

// applyCloudflare writes a domain's records with the token, saves the
// token for DNS-based certificate validation, and re-checks.
func (s *Server) applyCloudflare(r *http.Request, token, domain string) ([]cloudflare.Result, []dnscheck.Record, error) {
	ctx := r.Context()
	if token == "" {
		token = s.App.Store.Get(store.KeyCFToken)
	}
	cf := cloudflare.New(token)
	cf.Base = s.CloudflareAPI
	if _, err := cf.Check(ctx, domain); err != nil {
		return nil, nil, err
	}
	token = cf.Token
	d, err := s.App.Store.DomainByName(ctx, domain)
	if err != nil {
		return nil, nil, err
	}
	p := s.App.DNSParams(d)
	// Fill in "found" values so SPF merging knows the current state.
	recs := dnscheck.CheckAll(ctx, s.App.Resolver, p)
	results := cf.Apply(ctx, recs)
	if s.App.Store.Get(store.KeyCFToken) != token {
		s.App.Store.Set(ctx, store.KeyCFToken, token)
	}
	s.App.Events.Info("setup", "已通过 Cloudflare 写入 %s 的 DNS 记录", domain)
	return results, dnscheck.CheckAll(ctx, s.App.Resolver, p), nil
}

func (s *Server) certsResponse() map[string]any {
	st := s.App.Store
	hosts := s.App.Hosts()
	var statuses []any
	all := len(hosts) > 0
	for _, h := range hosts {
		hs := s.App.TLS.HostStatus(h)
		statuses = append(statuses, hs)
		if hs.State != "ok" {
			all = false
		}
	}
	return map[string]any{
		"certs":     statuses,
		"ready":     all,
		"https_url": "https://" + st.WebHost() + "/setup?token=" + st.Get(store.KeySetupToken),
	}
}

func (s *Server) handleSetupCertsStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Force bool `json:"force"`
	}
	readJSON(r, &in)
	if !in.Force {
		recs, err := s.primaryRecords(r, true)
		if err != nil {
			writeError(w, http.StatusBadRequest, "请先填写域名")
			return
		}
		if !dnsResponse(recs)["ready"].(bool) {
			writeError(w, http.StatusBadRequest, "还有必填的 DNS 记录没有生效")
			return
		}
	}
	s.setStep(r, 4) // certificates are only requested from this step on
	s.App.RetryCerts(r.Context())
	writeJSON(w, s.certsResponse())
}

func (s *Server) handleSetupCerts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.certsResponse())
}

func (s *Server) handleSetupAdmin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LocalPart   string `json:"local_part"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	st := s.App.Store
	dom := st.Get(store.KeyPrimaryDomain)
	if dom == "" {
		writeError(w, http.StatusBadRequest, "请先填写域名")
		return
	}
	mb, err := s.App.CreateMailbox(ctx, appCreate(in.LocalPart+"@"+dom, in.Password, in.DisplayName, store.RoleAdmin))
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, special := range []string{"postmaster", "abuse"} {
		if special == mb.LocalPart {
			continue
		}
		if _, err := st.AliasByAddress(ctx, special, dom); err == nil {
			continue
		}
		if _, err := st.MailboxByAddress(ctx, special, dom); err == nil {
			continue
		}
		s.App.CreateAlias(ctx, special+"@"+dom, []string{mb.Address()})
	}
	if err := st.SetMany(ctx, map[string]string{
		store.KeySetupDone: "1", store.KeySetupToken: "", store.KeySetupStep: "6",
	}); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("setup", "初始配置完成，管理员 %s", mb.Address())
	if err := s.startSession(w, r, mb); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "address": mb.Address()})
}
