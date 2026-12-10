package web

import (
	"context"
	"net/http/httptest"
	"testing"

	"burrow/internal/app"
	"burrow/internal/store"
)

func TestClientIPByAccessMode(t *testing.T) {
	ctx := context.Background()
	a, err := app.Open(ctx, t.TempDir(), app.Addrs{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	s := &Server{App: a}

	req := func(peer string, hdr map[string]string) (ip string, https bool) {
		r := httptest.NewRequest("GET", "http://mailbox.example.test/", nil)
		r.RemoteAddr = peer
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return s.clientIP(r).String(), s.isHTTPS(r)
	}
	mode := func(m, trusted string) {
		if err := a.Store.SetMany(ctx, map[string]string{store.KeyProxyMode: m, store.KeyTrustedProxies: trusted}); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, mode, trusted, peer string
		hdr                       map[string]string
		wantIP                    string
		wantHTTPS                 bool
	}{
		{"direct ignores headers", "direct", "", "203.0.113.5:4000",
			map[string]string{"CF-Connecting-IP": "198.51.100.9", "X-Forwarded-For": "198.51.100.9", "X-Forwarded-Proto": "https"}, "203.0.113.5", false},
		{"cloudflare edge", "cloudflare", "", "173.245.48.7:4000",
			map[string]string{"CF-Connecting-IP": "198.51.100.9", "X-Forwarded-Proto": "https"}, "198.51.100.9", true},
		{"cloudflare header from elsewhere is ignored", "cloudflare", "", "203.0.113.5:4000",
			map[string]string{"CF-Connecting-IP": "198.51.100.9", "X-Forwarded-Proto": "https"}, "203.0.113.5", false},
		{"own proxy, default trust", "proxy", "", "172.18.0.1:4000",
			map[string]string{"X-Forwarded-For": "198.51.100.1, 10.0.0.5", "X-Forwarded-Proto": "https"}, "198.51.100.1", true},
		{"own proxy, spoofed left entry", "proxy", "", "127.0.0.1:4000",
			map[string]string{"X-Forwarded-For": "1.2.3.4, 198.51.100.1"}, "198.51.100.1", false},
		{"own proxy, LAN visitor", "proxy", "", "127.0.0.1:4000",
			map[string]string{"X-Forwarded-For": "192.168.1.20"}, "192.168.1.20", false},
		{"untrusted peer with headers", "proxy", "127.0.0.1/32", "172.18.0.1:4000",
			map[string]string{"X-Forwarded-For": "198.51.100.1", "X-Forwarded-Proto": "https"}, "172.18.0.1", false},
		{"X-Real-IP fallback", "proxy", "10.1.2.3", "10.1.2.3:4000",
			map[string]string{"X-Real-IP": "198.51.100.2"}, "198.51.100.2", false},
	}
	for _, c := range cases {
		mode(c.mode, c.trusted)
		ip, https := req(c.peer, c.hdr)
		if ip != c.wantIP || https != c.wantHTTPS {
			t.Errorf("%s: got ip=%s https=%v, want ip=%s https=%v", c.name, ip, https, c.wantIP, c.wantHTTPS)
		}
	}
}

func TestProxySettingsValidation(t *testing.T) {
	kv := map[string]string{}
	bad := "cloud"
	if err := proxySettings(&bad, nil, kv); err == nil {
		t.Error("accepted unknown mode")
	}
	list := "10.0.0.0/8, 192.168.1.1\nnot-an-ip"
	if err := proxySettings(nil, &list, kv); err == nil {
		t.Error("accepted bad trusted proxy")
	}
	good := "10.0.0.0/8，192.168.1.1 ::1"
	if err := proxySettings(nil, &good, kv); err != nil {
		t.Error(err)
	}
}
