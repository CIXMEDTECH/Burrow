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
	"burrow/internal/queue"
	"burrow/internal/smtpd"
	"burrow/internal/store"
	"burrow/internal/tlsmgr"
	"burrow/internal/util"
)

// Version of Burrow. Release images override it with the git tag they
// were built from (see Dockerfile and .github/workflows/docker.yml).
var Version = "0.1.0"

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
	Auth      *auth.Authenticator
	TLS       *tlsmgr.Manager
	SMTP      *smtpd.Manager
	IMAP      *imapd.Server
	Resolver  *dnscheck.Resolver
	Started   time.Time

	// Restart asks main to exit so Docker restarts the container.
	Restart chan string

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
			Store: a.Store, Auth: a.Auth, Limiter: a.Limiter, Deliverer: a.Deliverer, Events: a.Events,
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
	if hosts := a.Hosts(); len(hosts) > 0 {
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
	a.SMTP.Close()
	a.IMAP.Close()
}

// Hosts returns the hostnames that need certificates.
func (a *App) Hosts() []string {
	hosts := []string{a.Store.MailHost(), a.Store.WebHost()}
	// Behind the user's own reverse proxy the proxy holds the web
	// certificate; Burrow only needs one for the mail ports.
	if a.Store.ProxyMode() == store.ProxyCustom {
		hosts = hosts[:1]
	}
	var out []string
	for _, h := range hosts {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

func (a *App) settingChanged(key string) {
	switch key {
	case store.KeyMailHost:
		go func() {
			a.TLS.Manage(context.Background(), a.Hosts())
			if err := a.SMTP.Restart(); err != nil {
				a.Events.Error("smtp", "重启 SMTP 失败: %v", err)
			}
		}()
	case store.KeyWebHost, store.KeyProxyMode:
		go a.TLS.Manage(context.Background(), a.Hosts())
	case store.KeyACMECA, store.KeyCFToken, store.KeyACMEEmail:
		go a.TLS.Reconfigure(context.Background())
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

// DetectIPs detects and stores public IPs (keeps manual values if
// detection fails).
func (a *App) DetectIPs(ctx context.Context) (v4, v6 net.IP) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); v4 = dnscheck.DetectPublicIP(ctx, false) }()
	go func() { defer wg.Done(); v6 = dnscheck.DetectPublicIP(ctx, true) }()
	wg.Wait()
	kv := map[string]string{}
	if v4 != nil {
		kv[store.KeyPublicIPv4] = v4.String()
	}
	if v6 != nil {
		kv[store.KeyPublicIPv6] = v6.String()
	} else {
		kv[store.KeyPublicIPv6] = ""
	}
	a.Store.SetMany(ctx, kv)
	return a.PublicIPs()
}

// EnvironmentChecks runs the server checks of setup step 1.
func (a *App) EnvironmentChecks(ctx context.Context) []dnscheck.Check {
	v4, v6 := a.DetectIPs(ctx)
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
	if v6 != nil {
		ip6.Status, ip6.Value = "ok", v6.String()
	} else {
		ip6.Status, ip6.Value = "info", "没有（可选）"
	}
	checks = append(checks, ip6)

	var wg sync.WaitGroup
	results := make([]dnscheck.Check, 7)
	ports := []struct {
		port  int
		title string
	}{{25, "入站 25 端口（收信）"}, {80, "入站 80 端口（申请证书）"}, {443, "入站 443 端口（管理后台）"}, {587, "入站 587 端口（客户端发信）"}, {993, "入站 993 端口（客户端收信）"}}
	wg.Add(2 + len(ports))
	go func() { defer wg.Done(); results[0] = dnscheck.CheckOutbound25(ctx) }()
	for i, p := range ports {
		go func(i, port int, title string) {
			defer wg.Done()
			results[1+i] = dnscheck.CheckInboundPort(ctx, v4, port, title)
		}(i, p.port, p.title)
	}
	go func() { defer wg.Done(); results[6] = dnscheck.CheckPTR(ctx, a.Resolver, v4, a.Store.MailHost()) }()
	wg.Wait()
	checks = append(checks, results...)
	a.envMu.Lock()
	a.envCache = checks
	a.envMu.Unlock()
	return checks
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
		MailHost: a.Store.MailHost(), WebHost: a.Store.WebHost(),
		IPv4: v4, IPv6: v6, DKIMSelector: d.DKIMSelector, DKIMPublic: d.DKIMPublic,
		WebViaCloudflare: a.Store.ProxyMode() == store.ProxyCloudflare,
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
