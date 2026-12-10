package dnscheck

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// Check is one line of a checklist.
type Check struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // ok, fail, warn, info
	Value  string `json:"value,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

// DetectPublicIP finds the server's public address. v6 selects IPv6.
func DetectPublicIP(ctx context.Context, v6 bool) net.IP {
	// OpenDNS answers "myip.opendns.com" with the asking address.
	server, qtype := "208.67.222.222:53", dns.TypeA
	if v6 {
		server, qtype = "[2620:119:35::35]:53", dns.TypeAAAA
	}
	m := new(dns.Msg)
	m.SetQuestion("myip.opendns.com.", qtype)
	c := &dns.Client{Timeout: 3 * time.Second}
	if resp, _, err := c.ExchangeContext(ctx, m, server); err == nil {
		for _, rr := range resp.Answer {
			switch x := rr.(type) {
			case *dns.A:
				return x.A
			case *dns.AAAA:
				return x.AAAA
			}
		}
	}
	// Fall back to HTTPS services.
	network := "tcp4"
	urls := []string{"https://api.ipify.org", "https://ipv4.icanhazip.com"}
	if v6 {
		network = "tcp6"
		urls = []string{"https://api6.ipify.org", "https://ipv6.icanhazip.com"}
	}
	d := &net.Dialer{Timeout: 4 * time.Second}
	client := &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
	}}
	for _, u := range urls {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 100))
		resp.Body.Close()
		if ip := net.ParseIP(strings.TrimSpace(string(body))); ip != nil {
			if (ip.To4() != nil) != v6 {
				return ip
			}
		}
	}
	return nil
}

// CheckOutbound25 tests whether the server can open SMTP connections to
// other mail servers. Many cloud providers block this by default. v6 tests
// IPv6 instead of IPv4.
func CheckOutbound25(ctx context.Context, v6 bool) Check {
	c := Check{ID: "outbound25", Title: "出站 25 端口（发信）"}
	network := "tcp4"
	targets := []string{"gmail.com", "outlook.com", "qq.com"}
	if v6 {
		c.ID, c.Title = "outbound25v6", "出站 25 端口（IPv6 发信）"
		network = "tcp6"
		// Mail servers known to accept SMTP over IPv6.
		targets = []string{"gmail.com", "yahoo.com", "outlook.com"}
	}
	var mu sync.Mutex
	var okHost string
	var lastErr error
	var wg sync.WaitGroup
	for _, dom := range targets {
		wg.Add(1)
		go func(dom string) {
			defer wg.Done()
			mxs, err := net.DefaultResolver.LookupMX(ctx, dom)
			if err != nil || len(mxs) == 0 {
				mu.Lock()
				lastErr = fmt.Errorf("查询 %s 的 MX 失败", dom)
				mu.Unlock()
				return
			}
			host := strings.TrimSuffix(mxs[0].Host, ".")
			d := net.Dialer{Timeout: 8 * time.Second}
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(host, "25"))
			if err != nil {
				mu.Lock()
				lastErr = err
				mu.Unlock()
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(8 * time.Second))
			line, err := bufio.NewReader(conn).ReadString('\n')
			if err == nil && strings.HasPrefix(line, "220") {
				fmt.Fprintf(conn, "QUIT\r\n")
				mu.Lock()
				okHost = host
				mu.Unlock()
			} else {
				mu.Lock()
				lastErr = fmt.Errorf("%s 没有返回 220 问候", host)
				mu.Unlock()
			}
		}(dom)
	}
	wg.Wait()
	if okHost != "" {
		c.Status = "ok"
		c.Value = "可以连到 " + okHost + ":25"
		return c
	}
	if lastErr != nil {
		c.Value = lastErr.Error()
	}
	if v6 {
		// IPv4 is what Burrow sends with by default, so this is not fatal.
		c.Status = "warn"
		c.Hint = "通过 IPv6 连不出 25 端口，所以不能打开“用 IPv6 发信”，Burrow 会继续只用 IPv4 发信，这不影响正常使用。原因可能是容器没有 IPv6 网络（见上面“容器的 IPv6 网络”），或者服务商封了 IPv6 的出站 25 端口。"
		return c
	}
	c.Status = "fail"
	c.Hint = "服务器连不出 25 端口，邮件发不出去。很多云服务商默认封锁出站 25 端口（如阿里云、腾讯云、AWS、Google Cloud），请到服务商后台提交工单申请解封，或换一家不封 25 端口的 VPS。"
	return c
}

// ContainerIPv6 reports whether this process has an IPv6 address other
// than loopback and link-local, i.e. whether it can use IPv6 at all. In
// Docker's default network it has none, even if the host does.
func ContainerIPv6() bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() != nil {
			continue
		}
		if n.IP.IsGlobalUnicast() {
			return true
		}
	}
	return false
}

// CheckInboundPorts6 tries to reach each port on the public IPv6 address.
// It needs IPv6 inside the container to test anything.
func CheckInboundPorts6(ctx context.Context, ip net.IP, ports []int) Check {
	c := Check{ID: "ports6", Title: "入站端口（IPv6）"}
	if !ContainerIPv6() {
		c.Status = "info"
		c.Value = "无法检测"
		c.Hint = "容器里没有 IPv6，没法从内部测试。请自行确认防火墙和安全组对 IPv6 也放行了这些端口。"
		return c
	}
	var mu sync.Mutex
	var bad []int
	var wg sync.WaitGroup
	for _, port := range ports {
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			d := net.Dialer{Timeout: 3 * time.Second}
			conn, err := d.DialContext(ctx, "tcp6", net.JoinHostPort(ip.String(), fmt.Sprint(port)))
			if err == nil {
				conn.Close()
				return
			}
			mu.Lock()
			bad = append(bad, port)
			mu.Unlock()
		}(port)
	}
	wg.Wait()
	if len(bad) == 0 {
		c.Status = "ok"
		c.Value = "全部可以连通"
		return c
	}
	sort.Ints(bad)
	c.Status = "warn"
	c.Value = "连不上：" + strings.ReplaceAll(strings.Trim(fmt.Sprint(bad), "[]"), " ", ", ")
	c.Hint = "请确认防火墙（ip6tables / ufw）和云服务商的安全组对 IPv6 也放行了这些 TCP 端口，很多安全组的 IPv4 和 IPv6 规则是分开的。如果暂时不想用 IPv6 收信，删掉 IPv6 地址和 AAAA 记录即可。"
	return c
}

// CheckInboundPort tries to reach ip:port from the server itself. Many
// networks do not allow this ("hairpin"), so failure is only a warning.
func CheckInboundPort(ctx context.Context, ip net.IP, port int, title string) Check {
	c := Check{ID: fmt.Sprintf("port%d", port), Title: title}
	if ip == nil {
		c.Status = "info"
		c.Hint = "不知道公网 IP，无法检测。"
		return c
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), fmt.Sprint(port)))
	if err == nil {
		conn.Close()
		c.Status = "ok"
		c.Value = "可以连通"
		return c
	}
	c.Status = "warn"
	c.Value = "无法从服务器内部确认"
	c.Hint = fmt.Sprintf("请确认防火墙和云服务商的安全组放行了 TCP %d 端口。有些网络不允许服务器连自己的公网地址，那样即使放行了这里也会显示黄色。", port)
	return c
}

// CheckPTR compares the reverse DNS of ip with the mail hostname. v6
// marks the IPv6 line, which only matters when sending over IPv6.
func CheckPTR(ctx context.Context, r *Resolver, ip net.IP, mailHost string, v6 bool) Check {
	c := Check{ID: "ptr", Title: "反向解析（PTR）"}
	if v6 {
		c.ID, c.Title = "ptr6", "反向解析（IPv6 PTR）"
	}
	if ip == nil {
		c.Status = "info"
		c.Hint = "不知道公网 IP，无法检测。"
		return c
	}
	names, err := r.PTR(ctx, ip)
	if err != nil || len(names) == 0 {
		c.Status = "warn"
		c.Value = "未设置"
	} else {
		c.Value = strings.Join(names, ", ")
		for _, n := range names {
			if mailHost != "" && strings.EqualFold(n, mailHost) {
				c.Status = "ok"
				return c
			}
		}
		c.Status = "warn"
	}
	switch {
	case mailHost != "" && v6:
		c.Status = "info"
		c.Hint = fmt.Sprintf("只有打开“用 IPv6 发信”时才需要：把 %s 的反向解析改成 %s。Gmail 等对 IPv6 发信要求比 IPv4 更严格，没有正确的 PTR 会直接拒收。", ip, mailHost)
	case mailHost != "":
		c.Hint = fmt.Sprintf("把 %s 的反向解析改成 %s。PTR 只能在 VPS 服务商的后台改（通常叫“反向 DNS”或“rDNS”），没有它 Gmail、Outlook 等可能把你的信当垃圾邮件。", ip, mailHost)
	default:
		c.Hint = "填好域名后，这里会告诉你 PTR 应该改成什么。"
	}
	return c
}
