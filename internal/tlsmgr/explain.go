package tlsmgr

import (
	"fmt"
	"strings"
)

// Explain turns an ACME error into advice a non-expert can act on. dns
// says a Cloudflare token is set (DNS validation); proxy says the user's
// own reverse proxy owns ports 80 and 443. It returns "" when it has
// nothing better than the raw error.
func Explain(host, raw string, dns, proxy bool) string {
	e := strings.ToLower(raw)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(e, s) {
				return true
			}
		}
		return false
	}
	forward := fmt.Sprintf("要么在 Burrow 里填 Cloudflare 令牌改用 DNS 验证（不经过 80/443 端口），要么在反向代理里给 %s 的 80 端口加一段 location /.well-known/acme-challenge/，转发到 Burrow 的 HTTP 端口（README 里有 Nginx 示例）。", host)

	switch {
	case has("ratelimited", "rate limit", "too many"):
		return "申请次数太多，被 Let's Encrypt 暂时限制了，请过一段时间再试（失败验证的限制是每个主机名每小时 5 次）。反复调试时，可以在设置里把签发环境改成“测试”。"
	case has("acme:error:caa"):
		return fmt.Sprintf("%s 的 CAA 记录不允许 Let's Encrypt 签发证书。在 DNS 里给 CAA 记录加上 letsencrypt.org，或删掉 CAA 记录。", host)

	// DNS validation through Cloudflare.
	case dns && has("expected 1 zone", "got 0 for"):
		return fmt.Sprintf("Cloudflare 令牌看不到 %s 所在的域名。创建令牌时区域资源要包含这个域名，权限要有“区域 → DNS → 编辑”和“区域 → 区域 → 读取”。", host)
	case dns && has("got error status", "http 403", "http 401", "authentication error", "invalid api token"):
		return "Cloudflare 拒绝了写入验证记录的请求。请确认令牌没有过期或被删除，并且有这个域名的“区域 → DNS → 编辑”权限，然后到设置里重新填写令牌。"
	case dns && has("incorrect txt", "no txt record", "acme:error:unauthorized", "acme:error:dns"):
		return fmt.Sprintf("Let's Encrypt 没查到 Burrow 通过 Cloudflare 添加的验证记录。请确认 %s 的 DNS 确实托管在这个 Cloudflare 账户里（域名注册商那边的 NS 指向 Cloudflare），然后重试。", host)

	// HTTP-01 / TLS-ALPN-01.
	case has("acme:error:tls", "no application protocol", "tls-alpn"):
		if proxy {
			return "Let's Encrypt 通过 443 端口验证时连到的是你的反向代理，而不是 Burrow。" + forward
		}
		return fmt.Sprintf("Let's Encrypt 通过 443 端口验证时，回应的不是 Burrow。请检查：%s 没有开 Cloudflare 代理（橙色云朵），A/AAAA 记录指向这台服务器，443 端口没有被 Nginx 等其他程序占用。", host)
	case has("acme:error:dns", "nxdomain", "no valid a records", "no valid ip addresses", "servfail"):
		return fmt.Sprintf("Let's Encrypt 查不到 %s 的 DNS 记录。请先添加指向这台服务器的 A 记录，DNS 生效可能需要几分钟。", host)
	case has("acme:error:connection", "timeout during connect", "connection refused", "connection reset", "no route to host"):
		msg := fmt.Sprintf("Let's Encrypt 连不上 %s。请检查 A/AAAA 记录是否指向这台服务器，防火墙和云服务商安全组是否放行了 80 端口。如果有 AAAA 记录，Let's Encrypt 会优先用 IPv6 访问，IPv6 也要放行。", host)
		if proxy {
			msg += forward
		}
		return msg
	case has("acme:error:unauthorized", "invalid response", "404"):
		if proxy {
			return fmt.Sprintf("Let's Encrypt 访问 http://%s/.well-known/acme-challenge/ 时，回应的是你的反向代理，没有转给 Burrow。", host) + forward
		}
		return fmt.Sprintf("Let's Encrypt 访问 http://%s/.well-known/acme-challenge/ 时，回应的不是 Burrow。请确认 A/AAAA 记录指向这台服务器，并且 80 端口没有被其他程序占用。", host)
	}
	if proxy && !dns {
		return "反向代理模式下 80 和 443 端口归你的代理管。" + forward
	}
	return ""
}
