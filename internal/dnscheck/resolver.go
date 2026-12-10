// Package dnscheck checks the server's environment and DNS records.
//
// Lookups go straight to the domain's authoritative name servers when
// possible, so a record the user just added turns green immediately instead
// of waiting for resolver caches to expire.
package dnscheck

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// ErrNoRecord means the name exists but has no records of the type, or
// does not exist.
var ErrNoRecord = errors.New("no record")

var recursive = []string{"1.1.1.1:53", "8.8.8.8:53", "9.9.9.9:53"}

// Resolver performs fresh DNS lookups.
type Resolver struct {
	mu    sync.Mutex
	zones map[string]zoneInfo
}

type zoneInfo struct {
	servers []string
	expires time.Time
}

// NewResolver creates a resolver.
func NewResolver() *Resolver { return &Resolver{zones: map[string]zoneInfo{}} }

func exchange(ctx context.Context, m *dns.Msg, server string) (*dns.Msg, error) {
	c := &dns.Client{Timeout: 4 * time.Second}
	r, _, err := c.ExchangeContext(ctx, m, server)
	if err == nil && r != nil && r.Truncated {
		c.Net = "tcp"
		r, _, err = c.ExchangeContext(ctx, m, server)
	}
	return r, err
}

func (r *Resolver) recursiveQuery(ctx context.Context, name string, qtype uint16) (*dns.Msg, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	m.RecursionDesired = true
	var lastErr error
	for _, s := range recursive {
		resp, err := exchange(ctx, m, s)
		if err == nil && resp.Rcode != dns.RcodeServerFailure {
			return resp, nil
		}
		lastErr = err
		if err == nil {
			lastErr = errors.New("SERVFAIL")
		}
	}
	// Last resort: the system resolver's server (e.g. inside a firewall
	// that blocks direct DNS).
	if conf, err := dns.ClientConfigFromFile("/etc/resolv.conf"); err == nil && len(conf.Servers) > 0 {
		resp, err := exchange(ctx, m, net.JoinHostPort(conf.Servers[0], conf.Port))
		if err == nil {
			return resp, nil
		}
	}
	return nil, lastErr
}

// zoneServers finds the authoritative servers for name.
func (r *Resolver) zoneServers(ctx context.Context, name string) []string {
	name = dns.Fqdn(strings.ToLower(name))
	labels := dns.SplitDomainName(name)
	for i := 0; i < len(labels)-1; i++ {
		zone := dns.Fqdn(strings.Join(labels[i:], "."))
		r.mu.Lock()
		zi, ok := r.zones[zone]
		r.mu.Unlock()
		if ok && time.Now().Before(zi.expires) {
			if len(zi.servers) > 0 {
				return zi.servers
			}
			continue
		}
		resp, err := r.recursiveQuery(ctx, zone, dns.TypeNS)
		if err != nil {
			return nil
		}
		var hosts []string
		for _, rr := range resp.Answer {
			if ns, ok := rr.(*dns.NS); ok {
				hosts = append(hosts, ns.Ns)
			}
		}
		var servers []string
		for _, h := range hosts {
			ar, err := r.recursiveQuery(ctx, h, dns.TypeA)
			if err != nil {
				continue
			}
			for _, rr := range ar.Answer {
				if a, ok := rr.(*dns.A); ok {
					servers = append(servers, net.JoinHostPort(a.A.String(), "53"))
				}
			}
			if len(servers) >= 3 {
				break
			}
		}
		r.mu.Lock()
		r.zones[zone] = zoneInfo{servers: servers, expires: time.Now().Add(10 * time.Minute)}
		r.mu.Unlock()
		if len(servers) > 0 {
			return servers
		}
	}
	return nil
}

// query asks the authoritative servers first, then a public resolver.
func (r *Resolver) query(ctx context.Context, name string, qtype uint16) ([]dns.RR, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	m.RecursionDesired = false
	for _, s := range r.zoneServers(ctx, name) {
		resp, err := exchange(ctx, m, s)
		if err != nil || resp.Rcode == dns.RcodeServerFailure || resp.Rcode == dns.RcodeRefused {
			continue
		}
		if resp.Rcode == dns.RcodeNameError {
			return nil, ErrNoRecord
		}
		var out, cname []dns.RR
		for _, rr := range resp.Answer {
			if rr.Header().Rrtype == qtype {
				out = append(out, rr)
			} else if rr.Header().Rrtype == dns.TypeCNAME {
				cname = append(cname, rr)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		if len(cname) > 0 {
			break // follow the alias through a recursive resolver
		}
		if !resp.Authoritative && len(resp.Ns) > 0 {
			break // referral: let the recursive resolver handle it
		}
		return nil, ErrNoRecord
	}
	resp, err := r.recursiveQuery(ctx, name, qtype)
	if err != nil {
		return nil, err
	}
	if resp.Rcode == dns.RcodeNameError {
		return nil, ErrNoRecord
	}
	var out []dns.RR
	for _, rr := range resp.Answer {
		if rr.Header().Rrtype == qtype {
			out = append(out, rr)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoRecord
	}
	return out, nil
}

// TXT returns TXT records (multi-string records joined).
func (r *Resolver) TXT(ctx context.Context, name string) ([]string, error) {
	rrs, err := r.query(ctx, name, dns.TypeTXT)
	var out []string
	for _, rr := range rrs {
		out = append(out, strings.Join(rr.(*dns.TXT).Txt, ""))
	}
	return out, err
}

// MX returns MX records.
func (r *Resolver) MX(ctx context.Context, name string) ([]*net.MX, error) {
	rrs, err := r.query(ctx, name, dns.TypeMX)
	var out []*net.MX
	for _, rr := range rrs {
		mx := rr.(*dns.MX)
		out = append(out, &net.MX{Host: mx.Mx, Pref: mx.Preference})
	}
	return out, err
}

// IPs returns A (v6=false) or AAAA (v6=true) addresses.
func (r *Resolver) IPs(ctx context.Context, name string, v6 bool) ([]net.IP, error) {
	t := dns.TypeA
	if v6 {
		t = dns.TypeAAAA
	}
	rrs, err := r.query(ctx, name, t)
	var out []net.IP
	for _, rr := range rrs {
		switch x := rr.(type) {
		case *dns.A:
			out = append(out, x.A)
		case *dns.AAAA:
			out = append(out, x.AAAA)
		}
	}
	return out, err
}

// SRV returns SRV records.
func (r *Resolver) SRV(ctx context.Context, name string) ([]*net.SRV, error) {
	rrs, err := r.query(ctx, name, dns.TypeSRV)
	var out []*net.SRV
	for _, rr := range rrs {
		s := rr.(*dns.SRV)
		out = append(out, &net.SRV{Target: s.Target, Port: s.Port, Priority: s.Priority, Weight: s.Weight})
	}
	return out, err
}

// PTR returns reverse DNS names for ip.
func (r *Resolver) PTR(ctx context.Context, ip net.IP) ([]string, error) {
	arpa, err := dns.ReverseAddr(ip.String())
	if err != nil {
		return nil, err
	}
	resp, err := r.recursiveQuery(ctx, arpa, dns.TypePTR)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range resp.Answer {
		if p, ok := rr.(*dns.PTR); ok {
			out = append(out, strings.TrimSuffix(p.Ptr, "."))
		}
	}
	if len(out) == 0 {
		return nil, ErrNoRecord
	}
	return out, nil
}

// spfResolver adapts Resolver to blitiri.com.ar/go/spf.
type spfResolver struct{ r *Resolver }

func (s spfResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	out, err := s.r.TXT(ctx, name)
	return out, dnsErr(name, err)
}

func (s spfResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	out, err := s.r.MX(ctx, name)
	return out, dnsErr(name, err)
}

func (s spfResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	var out []net.IPAddr
	v4, err4 := s.r.IPs(ctx, host, false)
	v6, err6 := s.r.IPs(ctx, host, true)
	for _, ip := range append(v4, v6...) {
		out = append(out, net.IPAddr{IP: ip})
	}
	if len(out) == 0 {
		if err4 != nil && !errors.Is(err4, ErrNoRecord) {
			return nil, dnsErr(host, err4)
		}
		return nil, dnsErr(host, err6)
	}
	return out, nil
}

func (s spfResolver) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	out, err := s.r.PTR(ctx, net.ParseIP(addr))
	return out, dnsErr(addr, err)
}

func dnsErr(name string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNoRecord) {
		return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return &net.DNSError{Err: err.Error(), Name: name, IsTemporary: true}
}
