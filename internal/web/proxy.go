package web

import (
	"errors"
	"net"
	"net/http"
	"strings"

	"burrow/internal/dnscheck"
	"burrow/internal/store"
)

// The web console can sit behind Cloudflare or the user's own reverse
// proxy. Forwarding headers are only believed when the connection really
// comes from such a proxy, so nobody can fake their address by sending
// the headers directly.

// ParseTrusted parses a list of IP addresses and CIDR ranges separated by
// commas, spaces or new lines.
func ParseTrusted(list string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, f := range strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '，'
	}) {
		if strings.EqualFold(f, "cloudflare") {
			// The user's proxy sits behind Cloudflare's orange cloud:
			// Cloudflare's edges are trusted hops in X-Forwarded-For.
			out = append(out, dnscheck.CloudflareNets()...)
			continue
		}
		if !strings.Contains(f, "/") {
			ip := net.ParseIP(f)
			if ip == nil {
				return nil, errors.New("“" + f + "” 不是 IP 地址或网段")
			}
			bits := 128
			if ip.To4() != nil {
				ip, bits = ip.To4(), 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(f)
		if err != nil {
			return nil, errors.New("“" + f + "” 不是 IP 地址或网段")
		}
		out = append(out, n)
	}
	return out, nil
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func peerIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

// fromProxy reports whether the connection comes from a proxy that the
// chosen access mode trusts.
func (s *Server) fromProxy(r *http.Request) bool {
	peer := peerIP(r)
	switch s.App.Store.ProxyMode() {
	case store.ProxyCloudflare:
		return peer != nil && dnscheck.IsCloudflare(peer)
	case store.ProxyCustom:
		nets, _ := ParseTrusted(s.App.Store.TrustedProxies())
		return inNets(peer, nets)
	}
	return false
}

// clientIP returns the visitor's address, taking the access mode into
// account. It is what logs and brute-force protection see.
func (s *Server) clientIP(r *http.Request) net.IP {
	peer := peerIP(r)
	switch s.App.Store.ProxyMode() {
	case store.ProxyCloudflare:
		if peer != nil && dnscheck.IsCloudflare(peer) {
			if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); ip != nil {
				return ip
			}
		}
	case store.ProxyCustom:
		nets, _ := ParseTrusted(s.App.Store.TrustedProxies())
		if !inNets(peer, nets) {
			return peer
		}
		// Walk X-Forwarded-For from the right, skipping our own proxies;
		// the first address that isn't one of them is the visitor.
		var hops []string
		for _, v := range r.Header.Values("X-Forwarded-For") {
			hops = append(hops, strings.Split(v, ",")...)
		}
		for i := len(hops) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(hops[i]))
			if ip == nil {
				break
			}
			if !inNets(ip, nets) || i == 0 {
				return ip
			}
		}
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
			return ip
		}
	}
	return peer
}

// isHTTPS reports whether the browser is on HTTPS, either directly or at
// a trusted proxy.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.fromProxy(r) {
		return false
	}
	return forwardedHTTPS(r)
}

// forwardedHTTPS reports whether a proxy says the browser used HTTPS:
// X-Forwarded-Proto from the proxy, or Cloudflare's CF-Visitor (which
// still says https when Cloudflare reaches the proxy over plain HTTP).
func forwardedHTTPS(r *http.Request) bool {
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	if strings.EqualFold(strings.TrimSpace(proto), "https") {
		return true
	}
	return strings.Contains(strings.ReplaceAll(r.Header.Get("CF-Visitor"), " ", ""), `"scheme":"https"`)
}

// localProxyHTTPS reports a request that a proxy on this machine or the
// local network forwarded from an HTTPS connection, while the access mode
// doesn't say there is such a proxy. Redirecting it to HTTPS would loop.
func localProxyHTTPS(r *http.Request) bool {
	peer := peerIP(r)
	return peer != nil && (peer.IsLoopback() || peer.IsPrivate()) && forwardedHTTPS(r)
}

// proxySettings validates an access mode and trusted proxy list for saving.
func proxySettings(mode, trusted *string, kv map[string]string) error {
	if mode != nil {
		switch *mode {
		case store.ProxyDirect, store.ProxyCloudflare, store.ProxyCustom:
			kv[store.KeyProxyMode] = *mode
		default:
			return errors.New("访问方式只能是 direct、cloudflare 或 proxy")
		}
	}
	if trusted != nil {
		t := strings.TrimSpace(*trusted)
		nets, err := ParseTrusted(t)
		if err != nil {
			return errors.New("受信任的代理地址：" + err.Error())
		}
		if len(nets) == 0 {
			t = "" // back to the default list
		}
		kv[store.KeyTrustedProxies] = t
	}
	return nil
}
