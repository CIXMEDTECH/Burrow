// Package util holds small helpers shared across packages.
package util

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net"
	"strings"

	"golang.org/x/net/idna"
)

// ErrBadAddress is returned for malformed email addresses.
var ErrBadAddress = errors.New("invalid email address")

// NormalizeDomain lowercases a domain and converts it to its ASCII form.
func NormalizeDomain(d string) (string, error) {
	d = strings.TrimSuffix(strings.TrimSpace(strings.ToLower(d)), ".")
	if d == "" {
		return "", errors.New("empty domain")
	}
	ascii, err := idna.Lookup.ToASCII(d)
	if err != nil {
		return "", err
	}
	if !strings.Contains(ascii, ".") || len(ascii) > 253 {
		return "", errors.New("invalid domain")
	}
	return ascii, nil
}

// SplitAddress splits and normalizes "local@domain". Local parts are
// lowercased: Burrow treats addresses case-insensitively.
func SplitAddress(addr string) (local, domain string, err error) {
	addr = strings.TrimSpace(addr)
	addr = strings.TrimPrefix(addr, "<")
	addr = strings.TrimSuffix(addr, ">")
	i := strings.LastIndexByte(addr, '@')
	if i <= 0 || i == len(addr)-1 {
		return "", "", ErrBadAddress
	}
	local = strings.ToLower(addr[:i])
	if len(local) > 64 || strings.ContainsAny(local, " \t\r\n<>,;") {
		return "", "", ErrBadAddress
	}
	domain, err = NormalizeDomain(addr[i+1:])
	if err != nil {
		return "", "", ErrBadAddress
	}
	return local, domain, nil
}

// NormalizeAddress returns the canonical "local@domain" form.
func NormalizeAddress(addr string) (string, error) {
	l, d, err := SplitAddress(addr)
	if err != nil {
		return "", err
	}
	return l + "@" + d, nil
}

// DomainOf returns the domain of an address, or "" if malformed.
func DomainOf(addr string) string {
	_, d, err := SplitAddress(addr)
	if err != nil {
		return ""
	}
	return d
}

// RandomToken returns n random bytes encoded as lowercase hex.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// RandomPassword returns a human-friendly random string like
// "abcd-efgh-ijkl-mnop" (base32, no ambiguous padding).
func RandomPassword(groups int) string {
	b := make([]byte, groups*5)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	s := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
	var parts []string
	for i := 0; i < groups; i++ {
		parts = append(parts, s[i*4:i*4+4])
	}
	return strings.Join(parts, "-")
}

// RemoteIP extracts the IP from a net.Addr.
func RemoteIP(a net.Addr) net.IP {
	switch v := a.(type) {
	case *net.TCPAddr:
		return v.IP
	case *net.UDPAddr:
		return v.IP
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

// IsPrivateIP reports whether ip is loopback, link-local or private. Such
// addresses usually mean the connection went through Docker's userland
// proxy, so the real client address is unknown.
func IsPrivateIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
}

// HexString encodes b as lowercase hex.
func HexString(b []byte) string { return hex.EncodeToString(b) }
