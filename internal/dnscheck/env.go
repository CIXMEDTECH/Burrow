package dnscheck

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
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
// other mail servers. Many cloud providers block this by default.
func CheckOutbound25(ctx context.Context) Check {
	c := Check{ID: "outbound25", Title: "出站 25 端口（发信）"}
	targets := []string{"gmail.com", "outlook.com", "qq.com"}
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
			conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(host, "25"))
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
	c.Status = "fail"
	if lastErr != nil {
		c.Value = lastErr.Error()
	}
	c.Hint = "服务器连不出 25 端口，邮件发不出去。很多云服务商默认封锁出站 25 端口（如阿里云、腾讯云、AWS、Google Cloud），请到服务商后台提交工单申请解封，或换一家不封 25 端口的 VPS。"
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

// CheckPTR compares the reverse DNS of ip with the mail hostname.
func CheckPTR(ctx context.Context, r *Resolver, ip net.IP, mailHost string) Check {
	c := Check{ID: "ptr", Title: "反向解析（PTR）"}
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
	if mailHost != "" {
		c.Hint = fmt.Sprintf("把 %s 的反向解析改成 %s。PTR 只能在 VPS 服务商的后台改（通常叫“反向 DNS”或“rDNS”），没有它 Gmail、Outlook 等可能把你的信当垃圾邮件。", ip, mailHost)
	} else {
		c.Hint = "填好域名后，这里会告诉你 PTR 应该改成什么。"
	}
	return c
}
