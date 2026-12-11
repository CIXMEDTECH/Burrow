// Package app wires Burrow's services together.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"burrow/internal/auth"
	"burrow/internal/config"
	"burrow/internal/db"
	"burrow/internal/delivery"
	"burrow/internal/dkimkeys"
	"burrow/internal/dnscheck"
	"burrow/internal/events"
	"burrow/internal/imapd"
	"burrow/internal/mailstore"
	"burrow/internal/netwatch"
	"burrow/internal/queue"
	"burrow/internal/smtpd"
	"burrow/internal/store"
	"burrow/internal/tlsmgr"
	"burrow/internal/util"
)

// Version of Burrow. Releases are made from this value: merging a new
// version into main publishes it (see .github/workflows/docker.yml). Edge
// and test builds pass a longer version such as 0.1.1-edge.abc1234.
var Version = "0.1.1"

// Addrs are the listen addresses. The defaults match docker-compose.yml.
type Addrs struct {
	SMTP, Submission, Submissions, IMAP, HTTP, HTTPS string
}

// App holds every service.
type App struct {
	Paths     config.Paths
	Boot      config.Bootstrap
	Addrs     Addrs
	DB        *db.DB
	Store     *store.Store
	Events    *events.Log
	Mail      *mailstore.Mailstore
	Queue     *queue.Queue
	Deliverer *delivery.Deliverer
	Limiter   *auth.Limiter
	Watch     *netwatch.Watch
	Auth      *auth.Authenticator
	TLS       *tlsmgr.Manager
	SMTP      *smtpd.Manager
	IMAP      *imapd.Server
	Resolver  *dnscheck.Resolver
	Started   time.Time

	// Restart asks main to exit so Docker restarts the container.
	Restart chan string

	// CheckIPv6Sending replaces VerifyIPv6Sending's network checks (tests).
	CheckIPv6Sending func(ctx context.Context) error

	envMu    sync.Mutex
	envCache []dnscheck.Check
}

// Open opens the database and creates the services (nothing listens yet).
func Open(ctx context.Context, dataDir string, addrs Addrs) (*App, error) {
	a := &App{Paths: config.NewPaths(dataDir), Addrs: addrs, Started: time.Now(), Restart: make(chan string, 1)}
	if err := a.Paths.Ensure(); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	boot, err := config.LoadBootstrap(a.Paths)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.Paths.Config, err)
	}
	a.Boot = boot
	switch boot.DBDriver {
	case "postgres":
		a.DB, err = db.OpenPostgres(boot.DBDSN)
	default:
		a.DB, err = db.OpenSQLite(a.Paths.DB)
	}
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := a.DB.Migrate(ctx); err != nil {
		return nil, err
	}
	if a.Store, err = store.New(ctx, a.DB); err != nil {
		return nil, err
	}
	if a.Store.Get(store.KeySecret) == "" {
		a.Store.Set(ctx, store.KeySecret, util.RandomToken(32))
	}

	a.Events = events.New(a.Store)
	a.Resolver = dnscheck.NewResolver()
	a.Limiter = auth.NewLimiter()
	a.Limiter.Threshold = func() int { return a.Store.GetInt(store.KeyBanThreshold, 10) }
	a.Limiter.BanFor = func() time.Duration { return time.Duration(a.Store.GetInt(store.KeyBanMinutes, 30)) * time.Minute }
	a.Limiter.OnBan = func(b auth.Ban) {
		a.Events.Warn("auth", "已临时封禁 %s 到 %s（%d 次登录失败：%s）", b.IP, b.Until.Format("15:04"), b.Count, b.Reason)
	}
	a.Watch = netwatch.New()
	a.Watch.OnHidden = func(r netwatch.Report) {
		who := "内网地址 " + r.LastIP
		if r.Gateway {
			who = " Docker 网关 " + r.LastIP
		}
		a.Events.Warn("network", "过去 24 小时有 %d 次收信连接来自%s，看不到对方的真实地址。多半是 IPv6 访客被 Docker 转成了网关地址，SPF 检查和登录封禁对它们不起作用。打开容器的 IPv6 即可解决（见 README 的 IPv6 一节）。", r.Private, who)
	}
	a.Auth = &auth.Authenticator{Store: a.Store, Limiter: a.Limiter, OnFailure: func(p auth.Protocol, ip net.IP, user string, err error) {
		slog.Info("login failed", "proto", p, "ip", ip, "user", user, "err", err)
	}}
	a.Mail = mailstore.New(a.Store, a.Paths.Mail)
	a.Queue = queue.New(a.Store, a.Events, a.Paths.Queue)
	a.Deliverer = &delivery.Deliverer{Store: a.Store, Mail: a.Mail, Queue: a.Queue, Events: a.Events}
	a.Queue.Bounce = a.Deliverer.Bounce
	a.TLS = tlsmgr.New(a.Store, a.Events, a.Paths.Certs)

	a.SMTP = &smtpd.Manager{
		Deps: smtpd.Deps{
			Store: a.Store, Auth: a.Auth, Limiter: a.Limiter, Watch: a.Watch, Deliverer: a.Deliverer, Events: a.Events,
			TLSConfig: func() *tls.Config { return a.TLS.MailTLSConfig() },
			Signer:    a.Sign,
		},
		MXAddr: addrs.SMTP, SubmissionAddr: addrs.Submission, SubmissionsAddr: addrs.Submissions,
	}
	a.IMAP = &imapd.Server{
		Store: a.Store, Mail: a.Mail, Auth: a.Auth, Limiter: a.Limiter, Events: a.Events,
		TLSConfig: a.TLS.MailTLSConfig, Addr: addrs.IMAP,
	}
	a.Store.OnChange(a.settingChanged)
	return a, nil
}

// StartMail starts the queue and the SMTP and IMAP servers.
func (a *App) StartMail(ctx context.Context) error {
	if hosts := a.certHosts(); len(hosts) > 0 {
		a.TLS.Manage(ctx, hosts)
	}
	go a.Queue.Run(ctx)
	go a.maintenance(ctx)
	if err := a.SMTP.Start(); err != nil {
		return fmt.Errorf("SMTP: %w", err)
	}
	if err := a.IMAP.Start(); err != nil {
		return fmt.Errorf("IMAP: %w", err)
	}
	return nil
}

// Close stops the mail servers.
func (a *App) Close() {
	a.TLS.Stop()
	a.SMTP.Close()
	a.IMAP.Close()
}

// Hosts returns the hostnames that need certificates.
func (a *App) Hosts() []string {
	hosts := []string{a.Store.MailHost()}
	// Behind the user's own reverse proxy the proxy holds the web
	// certificate; Burrow only needs one for the mail ports.
	if a.Store.ProxyMode() != store.ProxyCustom {
		hosts = append(hosts, a.Store.WebHost())
	}
	hosts = append(hosts, a.Store.MailHostAliases()...)
	var out []string
	for _, h := range hosts {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// certHosts returns the host names to get certificates for. During setup
// nothing is requested before the certificate step: until then the DNS
// records and the Cloudflare token may not be in place, and every failed
// attempt counts against Let's Encrypt's limit of 5 failed validations
// per host name per hour.
func (a *App) certHosts() []string {
	if !a.Store.SetupDone() && a.Store.GetInt(store.KeySetupStep, 1) < 4 {
		return []string{}
	}
	return a.Hosts()
}

// RetryCerts starts fresh certificate attempts with the current settings.
func (a *App) RetryCerts(ctx context.Context) {
	a.TLS.Reconfigure(ctx, a.certHosts())
}

func (a *App) settingChanged(key string) {
	switch key {
	case store.KeyMailHost:
		go func() {
			a.TLS.Manage(context.Background(), a.certHosts())
			if err := a.SMTP.Restart(); err != nil {
				a.Events.Error("smtp", "重启 SMTP 失败: %v", err)
			}
		}()
	case store.KeyWebHost, store.KeyMailHostAliases:
		go a.TLS.Manage(context.Background(), a.certHosts())
	case store.KeyProxyMode, store.KeyACMECA, store.KeyCFToken, store.KeyACMEEmail:
		// The challenge type depends on these, so start over.
		go a.TLS.Reconfigure(context.Background(), a.certHosts())
	case store.KeyMaxMessageMB:
		go a.SMTP.Restart()
	}
}

func (a *App) maintenance(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		a.Store.PurgeExpired(ctx, time.Now().Add(-30*24*time.Hour).Unix())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// EnsureSetupToken returns the one-time setup token, creating it if needed.
func (a *App) EnsureSetupToken(ctx context.Context) string {
	tok := a.Store.Get(store.KeySetupToken)
	if tok == "" {
		t := util.RandomToken(12)
		tok = t[:4] + "-" + t[4:8] + "-" + t[8:12] + "-" + t[12:16] + "-" + t[16:20] + "-" + t[20:24]
		a.Store.Set(ctx, store.KeySetupToken, tok)
	}
	return tok
}

// Sign adds a DKIM signature for fromDomain when it is hosted here.
func (a *App) Sign(ctx context.Context, msg []byte, fromDomain string) []byte {
	dom, err := a.Store.DomainByName(ctx, fromDomain)
	if err != nil || dom.DKIMPrivate == "" {
		return msg
	}
	sig, err := dkimkeys.Sign(msg, dom.Name, dom.DKIMSelector, dom.DKIMPrivate)
	if err != nil {
		a.Events.Error("smtp", "DKIM 签名失败（%s）: %v", fromDomain, err)
		return msg
	}
	return append([]byte(sig), msg...)
}

// Errors for management operations.
var (
	ErrExists    = errors.New("已经存在")
	ErrLastAdmin = errors.New("这是最后一个管理员，不能删除或降级")
)

// AddDomain creates a domain with a fresh DKIM key.
func (a *App) AddDomain(ctx context.Context, name string) (*store.Domain, error) {
	n, err := util.NormalizeDomain(name)
	if err != nil {
		return nil, fmt.Errorf("域名格式不对: %w", err)
	}
	if _, err := a.Store.DomainByName(ctx, n); err == nil {
		return nil, ErrExists
	}
	priv, pub, err := dkimkeys.Generate()
	if err != nil {
		return nil, err
	}
	d := &store.Domain{Name: n, Active: true, DKIMSelector: dkimkeys.DefaultSelector, DKIMPrivate: priv, DKIMPublic: pub}
	if err := a.Store.CreateDomain(ctx, d); err != nil {
		return nil, err
	}
	a.Events.Info("system", "添加了域名 %s", n)
	return d, nil
}

// RotateDKIM replaces a domain's DKIM key. The selector changes so the old
// record can stay published while mail signed with it is in flight.
func (a *App) RotateDKIM(ctx context.Context, id int64) (*store.Domain, error) {
	d, err := a.Store.DomainByID(ctx, id)
	if err != nil {
		return nil, err
	}
	priv, pub, err := dkimkeys.Generate()
	if err != nil {
		return nil, err
	}
	sel := "burrow" + time.Now().Format("200601")
	if sel == d.DKIMSelector {
		sel += "b"
	}
	if err := a.Store.UpdateDomainDKIM(ctx, id, sel, priv, pub); err != nil {
		return nil, err
	}
	a.Events.Info("system", "已更换 %s 的 DKIM 密钥，新选择器 %s", d.Name, sel)
	return a.Store.DomainByID(ctx, id)
}

// CreateMailboxInput describes a new mailbox.
type CreateMailboxInput struct {
	Address     string
	Password    string
	DisplayName string
	Role        string
	QuotaBytes  int64
}

// CreateMailbox creates a mailbox and its default folders.
func (a *App) CreateMailbox(ctx context.Context, in CreateMailboxInput) (*store.Mailbox, error) {
	local, domain, err := util.SplitAddress(in.Address)
	if err != nil {
		return nil, errors.New("邮箱地址格式不对")
	}
	if strings.ContainsAny(local, "+*") {
		return nil, errors.New("邮箱名里不能有 + 或 *")
	}
	dom, err := a.Store.DomainByName(ctx, domain)
	if err != nil {
		return nil, fmt.Errorf("域名 %s 还没有添加", domain)
	}
	if _, err := a.Store.MailboxByAddress(ctx, local, domain); err == nil {
		return nil, ErrExists
	}
	if _, err := a.Store.AliasByAddress(ctx, local, domain); err == nil {
		return nil, errors.New("已有同名的别名")
	}
	if err := auth.CheckStrength(in.Password); err != nil {
		return nil, errors.New("密码至少 10 个字符")
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	if in.Role != store.RoleAdmin {
		in.Role = store.RoleUser
	}
	if in.QuotaBytes == 0 {
		in.QuotaBytes = int64(a.Store.GetInt(store.KeyDefaultQuota, 0)) << 20
	}
	mb := &store.Mailbox{DomainID: dom.ID, Domain: dom.Name, LocalPart: local, DisplayName: in.DisplayName,
		PasswordHash: hash, Role: in.Role, QuotaBytes: in.QuotaBytes, Active: true}
	err = a.DB.InTx(ctx, func(tx *db.Tx) error {
		if err := a.Store.CreateMailbox(ctx, tx, mb); err != nil {
			return err
		}
		return a.Mail.CreateDefaultFolders(ctx, tx, mb.ID)
	})
	if err != nil {
		return nil, err
	}
	a.Events.Info("system", "创建了邮箱 %s", mb.Address())
	return mb, nil
}

// DeleteMailbox deletes a mailbox and all its mail.
func (a *App) DeleteMailbox(ctx context.Context, id int64) error {
	mb, err := a.Store.MailboxByID(ctx, id)
	if err != nil {
		return err
	}
	if mb.IsAdmin() && mb.Active {
		if n, _ := a.Store.CountAdmins(ctx); n <= 1 {
			return ErrLastAdmin
		}
	}
	if err := a.Mail.DeleteMailboxData(ctx, id); err != nil {
		return err
	}
	if err := a.Store.DeleteMailbox(ctx, id); err != nil {
		return err
	}
	a.Events.Info("system", "删除了邮箱 %s", mb.Address())
	return nil
}

// DeleteDomain deletes a domain with its mailboxes and aliases.
func (a *App) DeleteDomain(ctx context.Context, id int64) error {
	d, err := a.Store.DomainByID(ctx, id)
	if err != nil {
		return err
	}
	mbs, err := a.Store.ListMailboxes(ctx, id)
	if err != nil {
		return err
	}
	admins, _ := a.Store.CountAdmins(ctx)
	for _, mb := range mbs {
		if mb.IsAdmin() && mb.Active {
			admins--
		}
	}
	if admins <= 0 {
		return errors.New("这个域名下有最后一个管理员，不能删除")
	}
	for _, mb := range mbs {
		a.Mail.DeleteMailboxData(ctx, mb.ID)
	}
	if err := a.Store.DeleteDomain(ctx, id); err != nil {
		return err
	}
	a.Events.Info("system", "删除了域名 %s", d.Name)
	return nil
}

// CreateAlias validates and creates an alias.
func (a *App) CreateAlias(ctx context.Context, address string, dests []string) (*store.Alias, error) {
	local, domain, err := util.SplitAddress(address)
	if err != nil {
		return nil, errors.New("别名地址格式不对")
	}
	dom, err := a.Store.DomainByName(ctx, domain)
	if err != nil {
		return nil, fmt.Errorf("域名 %s 还没有添加", domain)
	}
	if _, err := a.Store.MailboxByAddress(ctx, local, domain); err == nil {
		return nil, errors.New("已有同名的邮箱")
	}
	if _, err := a.Store.AliasByAddress(ctx, local, domain); err == nil {
		return nil, ErrExists
	}
	clean, err := cleanDests(dests)
	if err != nil {
		return nil, err
	}
	al := &store.Alias{DomainID: dom.ID, Domain: dom.Name, LocalPart: local, Destinations: clean, Active: true}
	if err := a.Store.CreateAlias(ctx, a.DB, al); err != nil {
		return nil, err
	}
	a.Events.Info("system", "创建了别名 %s → %s", al.Address(), strings.Join(clean, ", "))
	return al, nil
}

func cleanDests(dests []string) ([]string, error) {
	var out []string
	for _, d := range dests {
		if strings.TrimSpace(d) == "" {
			continue
		}
		n, err := util.NormalizeAddress(d)
		if err != nil {
			return nil, fmt.Errorf("目标地址 %q 格式不对", d)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, errors.New("至少需要一个目标地址")
	}
	return out, nil
}

// CleanDests normalizes alias destinations.
func CleanDests(d []string) ([]string, error) { return cleanDests(d) }

// PublicIPs returns the stored public addresses.
func (a *App) PublicIPs() (v4, v6 net.IP) {
	return net.ParseIP(a.Store.Get(store.KeyPublicIPv4)), net.ParseIP(a.Store.Get(store.KeyPublicIPv6))
}

// DetectIPs detects and stores public IPs. Manual values are kept when
// detection fails: in Docker's default network the container has no IPv6
// even though the host does.
func (a *App) DetectIPs(ctx context.Context) (v4, v6 net.IP) {
	v4, v6, _ = a.detectIPs(ctx)
	return v4, v6
}

// detectIPs also returns the IPv6 address seen from inside the container
// (nil if it can't reach the internet over IPv6).
func (a *App) detectIPs(ctx context.Context) (v4, v6, seen6 net.IP) {
	var seen4 net.IP
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); seen4 = dnscheck.DetectPublicIP(ctx, false) }()
	go func() { defer wg.Done(); seen6 = dnscheck.DetectPublicIP(ctx, true) }()
	wg.Wait()
	kv := map[string]string{}
	if seen4 != nil {
		kv[store.KeyPublicIPv4] = seen4.String()
	}
	if seen6 != nil {
		kv[store.KeyPublicIPv6] = seen6.String()
	}
	if len(kv) > 0 {
		a.Store.SetMany(ctx, kv)
	}
	v4, v6 = a.PublicIPs()
	return v4, v6, seen6
}

// Ports Burrow listens on, as the environment checks test them.
var inboundPorts = []struct {
	port  int
	title string
}{
	{25, "入站 25 端口（收信）"},
	{80, "入站 80 端口（申请证书）"},
	{443, "入站 443 端口（管理后台）"},
	{465, "入站 465 端口（客户端发信）"},
	{587, "入站 587 端口（客户端发信）"},
	{993, "入站 993 端口（客户端收信）"},
}

// EnvironmentChecks runs the server checks of setup step 1.
func (a *App) EnvironmentChecks(ctx context.Context) []dnscheck.Check {
	// The port checks connect to our own public address, which arrives
	// from a private address; don't count those as hidden clients.
	a.Watch.Pause(time.Minute)
	v4, v6, seen6 := a.detectIPs(ctx)
	mailHost := a.Store.MailHost()
	sendV6 := a.Store.GetBool(store.KeyOutboundIPv6)

	var checks []dnscheck.Check
	ipc := dnscheck.Check{ID: "ipv4", Title: "公网 IPv4 地址"}
	if v4 != nil {
		ipc.Status, ipc.Value = "ok", v4.String()
	} else {
		ipc.Status = "fail"
		ipc.Hint = "检测不到公网 IPv4。服务器需要一个公网 IPv4 地址才能收发邮件；如果检测有误，可以在下面手动填写。"
	}
	checks = append(checks, ipc)
	ip6 := dnscheck.Check{ID: "ipv6", Title: "公网 IPv6 地址"}
	switch {
	case v6 != nil && seen6 != nil:
		ip6.Status, ip6.Value = "ok", v6.String()
	case v6 != nil:
		ip6.Status, ip6.Value = "ok", v6.String()+"（手动填写）"
	default:
		ip6.Status, ip6.Value = "info", "没有（可选）"
		ip6.Hint = "没有 IPv6 也能正常收发邮件。如果服务器有 IPv6 但这里检测不到，多半是容器没开 IPv6，可以手动填写地址，再按 README 的 IPv6 一节打开容器的 IPv6。"
	}
	checks = append(checks, ip6)
	if v6 != nil {
		checks = append(checks, containerIPv6Check(seen6))
	}

	jobs := []func() dnscheck.Check{
		func() dnscheck.Check { return dnscheck.CheckOutbound25(ctx, false) },
	}
	for _, p := range inboundPorts {
		jobs = append(jobs, func() dnscheck.Check { return dnscheck.CheckInboundPort(ctx, v4, p.port, p.title) })
	}
	jobs = append(jobs, func() dnscheck.Check { return dnscheck.CheckPTR(ctx, a.Resolver, v4, mailHost, false) })
	if v6 != nil {
		ports := make([]int, len(inboundPorts))
		for i, p := range inboundPorts {
			ports[i] = p.port
		}
		jobs = append(jobs,
			func() dnscheck.Check { return dnscheck.CheckInboundPorts6(ctx, v6, ports) },
			func() dnscheck.Check { return dnscheck.CheckPTR(ctx, a.Resolver, v6, mailHost, true) },
			func() dnscheck.Check { return dnscheck.CheckOutbound25(ctx, true) },
		)
	}
	results := make([]dnscheck.Check, len(jobs))
	var wg sync.WaitGroup
	for i, job := range jobs {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = job() }()
	}
	wg.Wait()
	for i := range results {
		c := &results[i]
		if sendV6 && (c.ID == "ptr6" || c.ID == "outbound25v6") && c.Status != "ok" {
			c.Status = "fail"
			c.Hint = "已经打开了“用 IPv6 发信”，但这一项没通过，发往 Gmail 等的信可能被拒收。请修好它，或者到设置里关掉 IPv6 发信。" + c.Hint
		}
	}
	checks = append(checks, results...)
	a.envMu.Lock()
	a.envCache = checks
	a.envMu.Unlock()
	return checks
}

func containerIPv6Check(seen6 net.IP) dnscheck.Check {
	c := dnscheck.Check{ID: "container6", Title: "容器的 IPv6 网络"}
	switch {
	case seen6 != nil:
		c.Status, c.Value = "ok", "容器可以直接使用 IPv6"
	case dnscheck.ContainerIPv6():
		c.Status, c.Value = "warn", "容器有 IPv6 地址，但连不到外网"
		c.Hint = "检查 Docker 的 ip6tables 是否开启（Docker 27 起默认开启），以及服务器本身能不能访问 IPv6 网站。"
	default:
		c.Status, c.Value = "warn", "容器里没有 IPv6"
		c.Hint = "Docker 默认网络不带 IPv6。IPv6 访客照样连得进来，但 Burrow 只能看到 Docker 网关的地址，对这些来信做不了 SPF 检查，也没法封禁暴力破解的 IP，也不能用 IPv6 发信。按 README 的 IPv6 一节在 docker-compose.yml 里打开 enable_ipv6，或改用 network_mode: host。"
	}
	return c
}

// VerifyIPv6Sending checks what receiving servers check before they take
// mail over IPv6: the address Burrow sends from has a PTR naming the mail
// hostname, the mail hostname's AAAA includes that address, and port 25
// can be reached over IPv6. It returns nil when sending over IPv6 is safe.
func (a *App) VerifyIPv6Sending(ctx context.Context) error {
	if a.CheckIPv6Sending != nil {
		return a.CheckIPv6Sending(ctx)
	}
	mailHost := a.Store.MailHost()
	if mailHost == "" {
		return errors.New("还没有设置邮件主机名")
	}
	src := dnscheck.DetectPublicIP(ctx, true)
	if src == nil {
		return errors.New("容器连不上 IPv6 网络，没法用 IPv6 发信。请先按 README 的 IPv6 一节给容器打开 IPv6")
	}
	var mu sync.Mutex
	var problems []string
	fail := func(format string, args ...any) {
		mu.Lock()
		problems = append(problems, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		names, _ := a.Resolver.PTR(ctx, src)
		for _, n := range names {
			if strings.EqualFold(strings.TrimSuffix(n, "."), mailHost) {
				return
			}
		}
		fail("发信地址 %s 的反向解析（PTR）不是 %s", src, mailHost)
	}()
	go func() {
		defer wg.Done()
		ips, _ := a.Resolver.IPs(ctx, mailHost, true)
		for _, ip := range ips {
			if ip.Equal(src) {
				return
			}
		}
		fail("%s 的 AAAA 记录里没有发信地址 %s", mailHost, src)
	}()
	go func() {
		defer wg.Done()
		if c := dnscheck.CheckOutbound25(ctx, true); c.Status != "ok" {
			fail("通过 IPv6 连不出 25 端口")
		}
	}()
	wg.Wait()
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("还不能用 IPv6 发信：%s", strings.Join(problems, "；"))
	}
	return nil
}

// LastEnvironmentChecks returns the most recent environment checks.
func (a *App) LastEnvironmentChecks() []dnscheck.Check {
	a.envMu.Lock()
	defer a.envMu.Unlock()
	return a.envCache
}

// DNSParams returns the expected-records input for a domain.
func (a *App) DNSParams(d *store.Domain) dnscheck.Params {
	v4, v6 := a.PublicIPs()
	return dnscheck.Params{
		Domain: d.Name, Primary: d.Name == a.Store.Get(store.KeyPrimaryDomain),
		MailHost: a.Store.MailHost(), WebHost: a.Store.WebHost(), MailAliases: a.Store.MailHostAliases(),
		IPv4: v4, IPv6: v6, DKIMSelector: d.DKIMSelector, DKIMPublic: d.DKIMPublic,
		WebViaCloudflare: a.Store.ProxyMode() == store.ProxyCloudflare,
		OutboundIPv6:     a.Store.GetBool(store.KeyOutboundIPv6),
	}
}

// SwitchToPostgres copies all data to PostgreSQL and restarts.
func (a *App) SwitchToPostgres(ctx context.Context, dsn string) error {
	if a.DB.Dialect() == db.Postgres {
		return errors.New("已经在使用 PostgreSQL")
	}
	pg, err := db.OpenPostgres(dsn)
	if err != nil {
		return fmt.Errorf("连不上 PostgreSQL: %w", err)
	}
	defer pg.Close()
	if err := pg.Migrate(ctx); err != nil {
		return fmt.Errorf("初始化 PostgreSQL 失败: %w", err)
	}
	if err := db.CopyAll(ctx, a.DB, pg); err != nil {
		return fmt.Errorf("复制数据失败: %w", err)
	}
	if err := config.SaveBootstrap(a.Paths, config.Bootstrap{DBDriver: "postgres", DBDSN: dsn}); err != nil {
		return err
	}
	a.Events.Info("system", "数据已迁移到 PostgreSQL，Burrow 正在重启")
	// Keep the old SQLite file as a backup.
	a.DB.Exec(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	os.Rename(a.Paths.DB, a.Paths.DB+".migrated-"+time.Now().Format("20060102-150405"))
	select {
	case a.Restart <- "database switched to PostgreSQL":
	default:
	}
	return nil
}
