package tlsmgr

import (
	"strings"
	"testing"

	"github.com/caddyserver/certmagic"

	"burrow/internal/store"
)

// The error a user saw with Nginx on port 443 in reverse-proxy mode.
const alpnErr = "[mail.example.com] solving challenge: mail.example.com: [mail.example.com] authorization failed: HTTP 400 urn:ietf:params:acme:error:tls - 203.0.113.7: remote error: tls: no application protocol (ca=https://acme-staging-v02.api.letsencrypt.org/directory)"

func TestExplain(t *testing.T) {
	for _, c := range []struct {
		name, raw  string
		dns, proxy bool
		want       string
	}{
		{"tls-alpn behind proxy", alpnErr, false, true, "反向代理"},
		{"tls-alpn direct", alpnErr, false, false, "橙色云朵"},
		{"http-01 not forwarded", "authorization failed: HTTP 403 urn:ietf:params:acme:error:unauthorized - Invalid response from http://mail.example.com/.well-known/acme-challenge/x: 404", false, true, "location /.well-known/acme-challenge/"},
		{"firewall", "urn:ietf:params:acme:error:connection - Timeout during connect (likely firewall problem)", false, false, "安全组"},
		{"no A record", "urn:ietf:params:acme:error:dns - DNS problem: NXDOMAIN looking up A for mail.example.com", false, false, "A 记录"},
		{"rate limit", "urn:ietf:params:acme:error:rateLimited - too many failed authorizations recently", false, false, "测试"},
		{"cloudflare token rejected", "got error status: HTTP 403: [{Code:10000 Message:Authentication error}]", true, true, "Cloudflare 拒绝"},
		{"cloudflare zone not visible", "expected 1 zone, got 0 for example.com.", true, false, "看不到"},
	} {
		if got := Explain("mail.example.com", c.raw, c.dns, c.proxy); !strings.Contains(got, c.want) {
			t.Errorf("%s: Explain = %q, want it to mention %q", c.name, got, c.want)
		}
	}
	if got := Explain("mail.example.com", "something unexpected", false, false); got != "" {
		t.Errorf("unknown error explained as %q", got)
	}
}

func TestChallenges(t *testing.T) {
	for _, c := range []struct {
		name, token, mode string
		dns, http, alpn   bool
	}{
		{"direct", "", store.ProxyDirect, false, true, true},
		{"own proxy: 443 belongs to the proxy", "", store.ProxyCustom, false, true, false},
		{"token: DNS only", "cfat_x", store.ProxyDirect, true, false, false},
		{"token behind own proxy: DNS only", "cfut_x", store.ProxyCustom, true, false, false},
	} {
		var tmpl certmagic.ACMEIssuer
		applyChallenges(&tmpl, c.token, c.mode)
		if dns := tmpl.DNS01Solver != nil; dns != c.dns || !tmpl.DisableHTTPChallenge != c.http || !tmpl.DisableTLSALPNChallenge != c.alpn {
			t.Errorf("%s: dns=%v http=%v alpn=%v", c.name, dns, !tmpl.DisableHTTPChallenge, !tmpl.DisableTLSALPNChallenge)
		}
	}
}
