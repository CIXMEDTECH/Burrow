package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"burrow/internal/auth"
	"burrow/internal/store"
	"burrow/internal/util"
)

func (s *Server) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/account/password", s.requireOwner(s.handlePassword))
	mux.HandleFunc("POST /api/account/profile", s.requireOwner(s.handleProfile))
	mux.HandleFunc("POST /api/account/totp/begin", s.requireOwner(s.handleTOTPBegin))
	mux.HandleFunc("POST /api/account/totp/enable", s.requireOwner(s.handleTOTPEnable))
	mux.HandleFunc("POST /api/account/totp/disable", s.requireOwner(s.handleTOTPDisable))
	mux.HandleFunc("GET /api/account/app-passwords", s.requireOwner(s.handleAppPasswords))
	mux.HandleFunc("POST /api/account/app-passwords", s.requireOwner(s.handleAppPasswordCreate))
	mux.HandleFunc("DELETE /api/account/app-passwords/{id}", s.requireOwner(s.handleAppPasswordDelete))
	mux.HandleFunc("GET /api/account/client-config", s.requireOwner(s.handleClientConfig))
	mux.HandleFunc("GET /api/account/mobileconfig", s.requireOwner(s.handleMobileconfig))
	mux.HandleFunc("POST /api/account/mobileconfig/link", s.requireOwner(s.handleMobileconfigLink))
	mux.HandleFunc("GET /mobileconfig/{token}", s.handleMobileconfigToken)
	mux.HandleFunc("POST /api/account/test-mail", s.requireOwner(s.handleTestMail))
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !auth.VerifyPassword(mb.PasswordHash, in.Current) {
		s.App.Limiter.Fail(s.clientIP(r), "wrong current password")
		writeError(w, http.StatusBadRequest, "当前密码不对")
		return
	}
	if err := auth.CheckStrength(in.New); err != nil {
		writeError(w, http.StatusBadRequest, "新密码至少 10 个字符")
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.Store.SetPassword(r.Context(), mb.ID, hash); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("auth", "%s 修改了密码", mb.Address())
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	mb.DisplayName = strings.TrimSpace(in.DisplayName)
	if err := s.App.Store.UpdateMailbox(r.Context(), mb); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleTOTPBegin(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	if mb.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "两步验证已经开启")
		return
	}
	secret, url, qr, err := auth.NewTOTP("Burrow ("+s.App.Store.WebHost()+")", mb.Address())
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.Store.SetTOTP(r.Context(), mb.ID, secret, false); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"secret": secret, "url": url, "qr": qr})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if mb.TOTPSecret == "" || !auth.CheckTOTP(mb.TOTPSecret, strings.TrimSpace(in.Code)) {
		writeError(w, http.StatusBadRequest, "验证码不对，请确认手机时间准确后重试")
		return
	}
	if err := s.App.Store.SetTOTP(r.Context(), mb.ID, mb.TOTPSecret, true); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("auth", "%s 开启了两步验证", mb.Address())
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !auth.VerifyPassword(mb.PasswordHash, in.Password) {
		s.App.Limiter.Fail(s.clientIP(r), "wrong password disabling 2FA")
		writeError(w, http.StatusBadRequest, "密码不对")
		return
	}
	if err := s.App.Store.SetTOTP(r.Context(), mb.ID, "", false); err != nil {
		writeErr(w, err)
		return
	}
	s.App.Events.Info("auth", "%s 关闭了两步验证", mb.Address())
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAppPasswords(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.Store.ListAppPasswords(r.Context(), userFrom(r).ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if list == nil {
		list = []*store.AppPassword{}
	}
	writeJSON(w, list)
}

func (s *Server) handleAppPasswordCreate(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = "邮件客户端"
	}
	pw := util.RandomPassword(4)
	ap := &store.AppPassword{MailboxID: mb.ID, Name: truncate(in.Name, 60), PasswordHash: auth.HashAppPassword(pw)}
	if err := s.App.Store.CreateAppPassword(r.Context(), ap); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": ap.ID, "name": ap.Name, "password": pw})
}

func (s *Server) handleAppPasswordDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.App.Store.DeleteAppPassword(r.Context(), userFrom(r).ID, id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) clientConfig(mb *store.Mailbox) map[string]any {
	host := s.App.Store.MailHost()
	return map[string]any{
		"address":            mb.Address(),
		"username":           mb.Address(),
		"needs_app_password": mb.TOTPEnabled,
		"incoming": []map[string]any{
			{"protocol": "IMAP", "host": host, "port": 993, "security": "SSL/TLS"},
		},
		"outgoing": []map[string]any{
			{"protocol": "SMTP", "host": host, "port": 465, "security": "SSL/TLS"},
			{"protocol": "SMTP", "host": host, "port": 587, "security": "STARTTLS"},
		},
	}
}

func (s *Server) handleClientConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.clientConfig(userFrom(r)))
}

func uuid() string {
	t := util.RandomToken(16)
	return strings.ToUpper(t[0:8] + "-" + t[8:12] + "-4" + t[13:16] + "-a" + t[17:20] + "-" + t[20:32])
}

// mobileconfig is an Apple configuration profile that adds the mailbox to
// iOS / iPadOS / macOS Mail. It holds no password: the device asks for it
// while installing. The identifiers stay the same for an address, so
// installing it again replaces the account instead of adding a second one.
func (s *Server) mobileconfig(mb *store.Mailbox) []byte {
	mailHost := s.App.Store.MailHost()
	host := html.EscapeString(mailHost)
	addr := html.EscapeString(mb.Address())
	name := html.EscapeString(mb.DisplayName)
	if name == "" {
		name = addr
	}
	id := html.EscapeString(reverseDNS(mailHost) + ".burrow." + strings.ReplaceAll(mb.Address(), "@", ".at."))
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>EmailAccountDescription</key><string>%[1]s</string>
			<key>EmailAccountName</key><string>%[3]s</string>
			<key>EmailAccountType</key><string>EmailTypeIMAP</string>
			<key>EmailAddress</key><string>%[1]s</string>
			<key>IncomingMailServerAuthentication</key><string>EmailAuthPassword</string>
			<key>IncomingMailServerHostName</key><string>%[2]s</string>
			<key>IncomingMailServerPortNumber</key><integer>993</integer>
			<key>IncomingMailServerUseSSL</key><true/>
			<key>IncomingMailServerUsername</key><string>%[1]s</string>
			<key>OutgoingMailServerAuthentication</key><string>EmailAuthPassword</string>
			<key>OutgoingMailServerHostName</key><string>%[2]s</string>
			<key>OutgoingMailServerPortNumber</key><integer>465</integer>
			<key>OutgoingMailServerUseSSL</key><true/>
			<key>OutgoingMailServerUsername</key><string>%[1]s</string>
			<key>OutgoingPasswordSameAsIncomingPassword</key><true/>
			<key>PayloadDescription</key><string>Burrow mail account</string>
			<key>PayloadDisplayName</key><string>%[1]s</string>
			<key>PayloadIdentifier</key><string>%[4]s.account</string>
			<key>PayloadType</key><string>com.apple.mail.managed</string>
			<key>PayloadUUID</key><string>%[5]s</string>
			<key>PayloadVersion</key><integer>1</integer>
			<key>SMIMEEnabled</key><false/>
		</dict>
	</array>
	<key>PayloadDescription</key><string>把 %[1]s 添加到“邮件”App。安装时会要求输入邮箱密码。</string>
	<key>PayloadDisplayName</key><string>%[1]s</string>
	<key>PayloadIdentifier</key><string>%[4]s</string>
	<key>PayloadOrganization</key><string>%[2]s</string>
	<key>PayloadRemovalDisallowed</key><false/>
	<key>PayloadType</key><string>Configuration</string>
	<key>PayloadUUID</key><string>%[6]s</string>
	<key>PayloadVersion</key><integer>1</integer>
</dict>
</plist>
`, addr, host, name, id, uuid(), uuid()))
}

func reverseDNS(host string) string {
	parts := strings.Split(host, ".")
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, ".")
}

func (s *Server) writeMobileconfig(w http.ResponseWriter, mb *store.Mailbox) {
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", attachmentDisposition(strings.ReplaceAll(mb.Address(), "@", "_at_")+".mobileconfig"))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(s.mobileconfig(mb))
}

func (s *Server) handleMobileconfig(w http.ResponseWriter, r *http.Request) {
	s.writeMobileconfig(w, userFrom(r))
}

// A phone usually is not signed in to the web console, so the account
// page shows a QR code with a short-lived link to the profile instead.
const mobileconfigTTL = 15 * time.Minute

func (s *Server) signedToken(purpose string, id int64, ttl time.Duration) string {
	payload := fmt.Sprintf("%d.%d", id, time.Now().Add(ttl).Unix())
	mac := hmac.New(sha256.New, []byte(s.App.Store.Get(store.KeySecret)))
	mac.Write([]byte(purpose + ":" + payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) checkSignedToken(purpose, t string) (int64, bool) {
	parts := strings.Split(t, ".")
	if len(parts) != 3 {
		return 0, false
	}
	mac := hmac.New(sha256.New, []byte(s.App.Store.Get(store.KeySecret)))
	mac.Write([]byte(purpose + ":" + parts[0] + "." + parts[1]))
	if !hmac.Equal([]byte(base64.RawURLEncoding.EncodeToString(mac.Sum(nil))), []byte(parts[2])) {
		return 0, false
	}
	exp, _ := strconv.ParseInt(parts[1], 10, 64)
	if time.Now().Unix() > exp {
		return 0, false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	return id, err == nil
}

func (s *Server) handleMobileconfigLink(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	link := scheme + "://" + r.Host + "/mobileconfig/" + s.signedToken("mobileconfig", mb.ID, mobileconfigTTL)
	qr, err := auth.QRCode(link, 240)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"url": link, "qr": qr, "expires_at": time.Now().Add(mobileconfigTTL).Unix()})
}

func (s *Server) handleMobileconfigToken(w http.ResponseWriter, r *http.Request) {
	id, ok := s.checkSignedToken("mobileconfig", r.PathValue("token"))
	var mb *store.Mailbox
	if ok {
		mb, _ = s.App.Store.MailboxByID(r.Context(), id)
	}
	if mb == nil || !mb.Active {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusGone)
		io.WriteString(w, `<!DOCTYPE html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>链接已过期</title>`+
			`<body style="font:17px -apple-system,sans-serif;padding:32px;color:#1d1d1f"><h1 style="font-size:22px">这个链接已过期</h1>`+
			`<p>请回到电脑上的“我的账户”页面，重新生成二维码再扫一次。</p></body>`)
		return
	}
	s.writeMobileconfig(w, mb)
}

func (s *Server) handleTestMail(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	var in struct {
		To string `json:"to"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	body := fmt.Sprintf("这是一封来自 Burrow 的测试邮件。\n\n如果它在收件箱里（而不是垃圾邮件），说明 %s 的发信配置是好的。\n\nThis is a test message from Burrow on %s.\n", mb.Domain, s.App.Store.MailHost())
	if err := s.App.SendText(r.Context(), mb, []string{in.To}, "Burrow 测试邮件 / Test message", body); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleAutoconfig serves Thunderbird-style autoconfiguration (also used
// by Thunderbird for Android / K-9 Mail, Evolution and others). Clients
// fetch it from autoconfig.<domain>, which Burrow lists as an optional
// DNS record; it is also served on port 80 because clients try plain HTTP
// there when the name has no certificate.
func (s *Server) handleAutoconfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dom := ""
	if addr := r.URL.Query().Get("emailaddress"); addr != "" {
		if _, d, err := util.SplitAddress(addr); err == nil {
			dom = d
		}
	}
	if dom == "" {
		dom = strings.TrimPrefix(hostOnly(r.Host), "autoconfig.")
	}
	if d, err := s.App.Store.DomainByName(ctx, dom); err != nil || !d.Active {
		dom = s.App.Store.Get(store.KeyPrimaryDomain)
	}
	host := html.EscapeString(s.App.Store.MailHost())
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<clientConfig version="1.1">
  <emailProvider id="%[2]s">
    <domain>%[2]s</domain>
    <displayName>%[2]s</displayName>
    <displayShortName>%[2]s</displayShortName>
    <incomingServer type="imap">
      <hostname>%[1]s</hostname>
      <port>993</port>
      <socketType>SSL</socketType>
      <authentication>password-cleartext</authentication>
      <username>%%EMAILADDRESS%%</username>
    </incomingServer>
    <outgoingServer type="smtp">
      <hostname>%[1]s</hostname>
      <port>465</port>
      <socketType>SSL</socketType>
      <authentication>password-cleartext</authentication>
      <username>%%EMAILADDRESS%%</username>
    </outgoingServer>
    <outgoingServer type="smtp">
      <hostname>%[1]s</hostname>
      <port>587</port>
      <socketType>STARTTLS</socketType>
      <authentication>password-cleartext</authentication>
      <username>%%EMAILADDRESS%%</username>
    </outgoingServer>
  </emailProvider>
</clientConfig>
`, host, html.EscapeString(dom))
}

func isAutoconfigPath(p string) bool {
	return p == "/mail/config-v1.1.xml" || p == "/.well-known/autoconfig/mail/config-v1.1.xml"
}
