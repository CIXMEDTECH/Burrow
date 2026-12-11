package dnscheck

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"

	"blitiri.com.ar/go/spf"

	"burrow/internal/dkimkeys"
)

// Record is a DNS record Burrow needs, with its live state.
type Record struct {
	Type     string   `json:"type"`
	Name     string   `json:"name"` // relative to the domain ("@" = apex)
	FQDN     string   `json:"fqdn"`
	Value    string   `json:"value"`
	Priority int      `json:"priority,omitempty"`
	Purpose  string   `json:"purpose"`
	Required bool     `json:"required"`
	Manual   bool     `json:"manual,omitempty"` // set at the VPS provider, not in DNS
	Status   string   `json:"status"`           // ok, missing, wrong, warn, unchecked
	Found    []string `json:"found,omitempty"`
	Hint     string   `json:"hint,omitempty"`
	Proxied  bool     `json:"proxied,omitempty"` // found behind Cloudflare's proxy
	Proxy    bool     `json:"proxy,omitempty"`   // should be proxied (orange cloud)
	ProxyOK  bool     `json:"-"`                 // may be proxied: the web hostname
}

// Params describe what Burrow expects for a domain.
type Params struct {
	Domain       string
	Primary      bool // include host A/AAAA records and PTR
	MailHost     string
	WebHost      string
	MailAliases  []string // extra names for the mail ports (old imap./smtp. names)
	IPv4, IPv6   net.IP
	DKIMSelector string
	DKIMPublic   string
	// WebViaCloudflare: the web console is reached through Cloudflare's
	// proxy, so its records should have the orange cloud on.
	WebViaCloudflare bool
	// OutboundIPv6: mail is sent over IPv6, so the IPv6 PTR is required.
	OutboundIPv6 bool
}

func relName(fqdn, domain string) string {
	fqdn = strings.TrimSuffix(strings.ToLower(fqdn), ".")
	if fqdn == domain {
		return "@"
	}
	if strings.HasSuffix(fqdn, "."+domain) {
		return strings.TrimSuffix(fqdn, "."+domain)
	}
	return fqdn
}

// Expected returns the records Burrow needs, without checking them.
func Expected(p Params) []Record {
	var out []Record
	add := func(r Record) {
		r.Name = relName(r.FQDN, p.Domain)
		r.Status = "unchecked"
		out = append(out, r)
	}
	if p.Primary {
		if p.IPv4 != nil {
			add(Record{Type: "A", FQDN: p.MailHost, Value: p.IPv4.String(), Purpose: "邮件主机名指向这台服务器", Required: true})
			if p.WebHost != "" && p.WebHost != p.MailHost {
				add(Record{Type: "A", FQDN: p.WebHost, Value: p.IPv4.String(), Purpose: "网页主机名（管理后台）指向这台服务器", Required: true, ProxyOK: true, Proxy: p.WebViaCloudflare})
			}
		}
		if p.IPv6 != nil {
			add(Record{Type: "AAAA", FQDN: p.MailHost, Value: p.IPv6.String(), Purpose: "邮件主机名的 IPv6 地址", Required: false})
			if p.WebHost != "" && p.WebHost != p.MailHost {
				add(Record{Type: "AAAA", FQDN: p.WebHost, Value: p.IPv6.String(), Purpose: "网页主机名的 IPv6 地址", Required: false, ProxyOK: true, Proxy: p.WebViaCloudflare})
			}
		}
	}
	// Old names kept for devices that were set up with them; they live
	// in whichever hosted domain they belong to.
	for _, h := range p.MailAliases {
		if h != p.Domain && !strings.HasSuffix(h, "."+p.Domain) {
			continue
		}
		if p.IPv4 != nil {
			add(Record{Type: "A", FQDN: h, Value: p.IPv4.String(), Purpose: "旧的邮件主机名，让已经设置好的手机和电脑继续能用", Required: true})
		}
		if p.IPv6 != nil {
			add(Record{Type: "AAAA", FQDN: h, Value: p.IPv6.String(), Purpose: "旧的邮件主机名的 IPv6 地址", Required: false})
		}
	}
	add(Record{Type: "MX", FQDN: p.Domain, Value: p.MailHost, Priority: 10, Purpose: "告诉别的邮件服务器往哪里投递", Required: true})
	add(Record{Type: "TXT", FQDN: p.Domain, Value: "v=spf1 mx -all", Purpose: "SPF：只允许这台服务器代表这个域名发信", Required: true})
	if p.DKIMPublic != "" {
		add(Record{Type: "TXT", FQDN: p.DKIMSelector + "._domainkey." + p.Domain, Value: dkimkeys.TXTRecord(p.DKIMPublic), Purpose: "DKIM 公钥：收件方用它验证你的签名", Required: true})
	}
	add(Record{Type: "TXT", FQDN: "_dmarc." + p.Domain, Value: "v=DMARC1; p=quarantine; rua=mailto:postmaster@" + p.Domain, Purpose: "DMARC：告诉收件方怎么处理冒充你的邮件", Required: true})
	if p.IPv4 != nil {
		add(Record{Type: "A", FQDN: "autoconfig." + p.Domain, Value: p.IPv4.String(), Purpose: "Thunderbird 等邮件 App 输入地址和密码后自动填好服务器设置", Required: false})
	}
	add(Record{Type: "SRV", FQDN: "_submissions._tcp." + p.Domain, Value: "0 1 465 " + p.MailHost, Priority: 0, Purpose: "邮件客户端自动找到发信服务器", Required: false})
	add(Record{Type: "SRV", FQDN: "_imaps._tcp." + p.Domain, Value: "0 1 993 " + p.MailHost, Priority: 0, Purpose: "邮件客户端自动找到收信服务器", Required: false})
	if p.Primary && p.IPv4 != nil {
		add(Record{Type: "PTR", FQDN: p.IPv4.String(), Value: p.MailHost, Purpose: "反向解析，提高送达率（在 VPS 服务商后台设置）", Required: false, Manual: true})
	}
	if p.Primary && p.IPv6 != nil {
		purpose := "IPv6 反向解析，打开“用 IPv6 发信”前必须设置（在 VPS 服务商后台设置）"
		if p.OutboundIPv6 {
			purpose = "IPv6 反向解析，正在用 IPv6 发信，必须设置（在 VPS 服务商后台设置）"
		}
		add(Record{Type: "PTR", FQDN: p.IPv6.String(), Value: p.MailHost, Purpose: purpose, Required: p.OutboundIPv6, Manual: true})
	}
	return out
}

// CheckAll looks up every record concurrently.
func CheckAll(ctx context.Context, r *Resolver, p Params) []Record {
	recs := Expected(p)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Add(1)
		go func(rec *Record) {
			defer wg.Done()
			checkRecord(ctx, r, p, rec)
		}(&recs[i])
	}
	wg.Wait()
	return recs
}

func sameHost(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

func checkRecord(ctx context.Context, r *Resolver, p Params, rec *Record) {
	switch rec.Type {
	case "A", "AAAA":
		ips, err := r.IPs(ctx, rec.FQDN, rec.Type == "AAAA")
		for _, ip := range ips {
			rec.Found = append(rec.Found, ip.String())
		}
		if err != nil || len(ips) == 0 {
			rec.Status = "missing"
			return
		}
		want := net.ParseIP(rec.Value)
		for _, ip := range ips {
			if ip.Equal(want) {
				rec.Status = "ok"
				if len(ips) > 1 {
					rec.Status = "warn"
					rec.Hint = "还有其他地址，请删除多余的记录，只留这一条。"
				} else if rec.Proxy {
					rec.Status = "warn"
					rec.Hint = "你选择了经过 Cloudflare 访问后台，但这条记录没开代理。请在 Cloudflare 里打开代理（橙色云朵）。"
				}
				return
			}
		}
		if IsCloudflare(ips[0]) {
			rec.Proxied = true
			switch {
			case !rec.ProxyOK:
				rec.Status = "wrong"
				rec.Hint = "这条记录开了 Cloudflare 代理（橙色云朵）。Cloudflare 不转发邮件端口，请在 Cloudflare 里把它改成“仅 DNS”（灰色云朵）。"
			case rec.Proxy:
				rec.Status = "ok"
				rec.Hint = "已经过 Cloudflare 代理。Cloudflare 的 SSL/TLS 模式请选“完全”或“完全（严格）”。"
			default:
				rec.Status = "warn"
				rec.Hint = "这条记录开了 Cloudflare 代理（橙色云朵）。请把“网页后台访问方式”改成“经过 Cloudflare”，否则 Burrow 看不到访客的真实 IP，登录保护可能误封 Cloudflare 的节点。"
			}
			return
		}
		rec.Status = "wrong"
		rec.Hint = "指向了别的地址，请改成 " + rec.Value + "。"
	case "MX":
		mxs, err := r.MX(ctx, rec.FQDN)
		for _, mx := range mxs {
			rec.Found = append(rec.Found, fmt.Sprintf("%d %s", mx.Pref, strings.TrimSuffix(mx.Host, ".")))
		}
		if err != nil || len(mxs) == 0 {
			rec.Status = "missing"
			return
		}
		for _, mx := range mxs {
			if sameHost(mx.Host, rec.Value) {
				rec.Status = "ok"
				if len(mxs) > 1 {
					rec.Status = "warn"
					rec.Hint = "还有其他 MX 记录，部分邮件可能会被投到别处。不再使用旧邮箱服务的话请删掉它们。"
				}
				return
			}
		}
		rec.Status = "wrong"
		rec.Hint = "MX 指向了别的服务器，请改成 " + rec.Value + "。"
	case "TXT":
		txts, err := r.TXT(ctx, rec.FQDN)
		prefix := strings.SplitN(rec.Value, ";", 2)[0]
		if strings.HasPrefix(rec.Value, "v=spf1") {
			prefix = "v=spf1"
		}
		var matches []string
		for _, t := range txts {
			if strings.HasPrefix(strings.ToLower(t), strings.ToLower(prefix)) {
				matches = append(matches, t)
			}
		}
		rec.Found = matches
		if err != nil || len(matches) == 0 {
			rec.Status = "missing"
			return
		}
		switch {
		case prefix == "v=spf1":
			checkSPF(ctx, r, p, rec, matches)
		case strings.HasPrefix(rec.Value, "v=DKIM1"):
			want := strings.ReplaceAll(dkimP(rec.Value), " ", "")
			rec.Status = "wrong"
			rec.Hint = "公钥和 Burrow 生成的不一致，请整段复制替换。"
			for _, t := range matches {
				if strings.ReplaceAll(dkimP(t), " ", "") == want {
					rec.Status = "ok"
					rec.Hint = ""
				}
			}
		case strings.HasPrefix(rec.Value, "v=DMARC1"):
			rec.Status = "ok"
			if len(matches) > 1 {
				rec.Status = "wrong"
				rec.Hint = "只能有一条 DMARC 记录，请删掉多余的。"
			} else if strings.Contains(strings.ReplaceAll(strings.ToLower(matches[0]), " ", ""), "p=none") {
				rec.Status = "warn"
				rec.Hint = "策略是 p=none，冒充你的邮件不会被拦截。确认发信正常后建议改成 p=quarantine。"
			}
		}
	case "SRV":
		srvs, err := r.SRV(ctx, rec.FQDN)
		for _, s := range srvs {
			rec.Found = append(rec.Found, fmt.Sprintf("%d %d %d %s", s.Priority, s.Weight, s.Port, strings.TrimSuffix(s.Target, ".")))
		}
		if err != nil || len(srvs) == 0 {
			rec.Status = "missing"
			return
		}
		f := strings.Fields(rec.Value)
		for _, s := range srvs {
			if sameHost(s.Target, f[3]) && fmt.Sprint(s.Port) == f[2] {
				rec.Status = "ok"
				return
			}
		}
		rec.Status = "wrong"
		rec.Hint = "请改成 " + rec.Value + "。"
	case "PTR":
		ip := net.ParseIP(rec.FQDN)
		names, err := r.PTR(ctx, ip)
		rec.Found = names
		if err != nil || len(names) == 0 {
			rec.Status = "missing"
			rec.Hint = "到 VPS 服务商后台把 " + ip.String() + " 的反向解析设为 " + rec.Value + "。"
			return
		}
		for _, n := range names {
			if sameHost(n, rec.Value) {
				rec.Status = "ok"
				return
			}
		}
		rec.Status = "wrong"
		rec.Hint = "到 VPS 服务商后台把 " + ip.String() + " 的反向解析改成 " + rec.Value + "。"
	}
}

func dkimP(v string) string {
	for _, part := range strings.Split(v, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "p=") {
			return part[2:]
		}
	}
	return ""
}

func checkSPF(ctx context.Context, r *Resolver, p Params, rec *Record, matches []string) {
	if len(matches) > 1 {
		rec.Status = "wrong"
		rec.Hint = "一个域名只能有一条 SPF 记录（v=spf1 开头），请合并成一条。"
		return
	}
	if p.IPv4 == nil {
		rec.Status = "ok"
		return
	}
	res, err := spf.CheckHostWithSender(p.IPv4, p.MailHost, "postmaster@"+p.Domain,
		spf.WithContext(ctx), spf.WithResolver(spfResolver{r}))
	switch res {
	case spf.Pass:
		rec.Status = "ok"
	case spf.TempError:
		rec.Status = "warn"
		rec.Hint = "暂时无法验证 SPF（DNS 超时），稍后再试。"
	default:
		rec.Status = "wrong"
		rec.Hint = fmt.Sprintf("这条 SPF 不允许本服务器（%s）发信，结果是 %s。最简单的写法是 %s；已有其他发信服务的话，在原记录里加上 mx。", p.IPv4, res, rec.Value)
		if err != nil {
			rec.Hint += "（" + err.Error() + "）"
		}
	}
}

var cloudflareNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
		"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32",
	} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

// CloudflareNets returns Cloudflare's proxy address ranges.
func CloudflareNets() []*net.IPNet { return append([]*net.IPNet(nil), cloudflareNets...) }

// IsCloudflare reports whether ip belongs to Cloudflare's proxy.
func IsCloudflare(ip net.IP) bool {
	for _, n := range cloudflareNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Summary counts record states.
func Summary(recs []Record) (ok, problems, optional int) {
	for _, r := range recs {
		switch {
		case r.Status == "ok":
			ok++
		case r.Required && r.Status != "warn":
			problems++
		default:
			optional++
		}
	}
	return
}
