// Package netwatch notices when mail servers seem to connect from a
// private address. That almost always means Docker is hiding the real
// client: in a network without IPv6, Docker accepts IPv6 connections on
// the host and forwards them from its own gateway address. Burrow then
// can't check SPF for those senders or ban them after failed logins.
package netwatch

import (
	"bufio"
	"encoding/hex"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// Window is how far back connections are counted.
const Window = 24 * time.Hour

// Threshold is the number of private connections in Window that makes
// Report return something.
const Threshold = 3

// maxKept caps the timestamps kept per kind.
const maxKept = 2000

// Report describes recently hidden clients.
type Report struct {
	Private int    `json:"private"` // MX connections from private addresses in the last 24 hours
	Public  int    `json:"public"`  // MX connections from public addresses in the same time
	LastIP  string `json:"last_ip"` // the most recent private address
	Gateway bool   `json:"gateway"` // LastIP is this container's default gateway
	Since   int64  `json:"since"`   // unix time of the oldest counted private connection
}

// Watch counts inbound MX connections by kind of address.
type Watch struct {
	// OnHidden is called, at most once per Window, when Report first
	// becomes non-nil.
	OnHidden func(Report)
	// Gateway returns the container's default gateway (nil if unknown).
	Gateway func() net.IP

	mu          sync.Mutex
	now         func() time.Time
	private     []time.Time
	public      []time.Time
	lastPrivate net.IP
	pausedUntil time.Time
	warned      time.Time
}

// New returns a Watch that reads the gateway from /proc/net/route.
func New() *Watch { return &Watch{Gateway: DefaultGateway} }

func (w *Watch) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// Pause ignores private connections for d, e.g. while Burrow connects to
// its own public address to test its ports.
func (w *Watch) Pause(d time.Duration) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if until := w.clock().Add(d); until.After(w.pausedUntil) {
		w.pausedUntil = until
	}
}

// Seen records one inbound MX connection from ip.
func (w *Watch) Seen(ip net.IP) {
	if w == nil || ip == nil || ip.IsLoopback() {
		return
	}
	w.mu.Lock()
	now := w.clock()
	if isPrivate(ip) {
		if now.Before(w.pausedUntil) {
			w.mu.Unlock()
			return
		}
		w.private = keep(append(w.private, now), now)
		w.lastPrivate = ip
	} else {
		w.public = keep(append(w.public, now), now)
	}
	r := w.report(now)
	var notify func(Report)
	if r != nil && now.Sub(w.warned) >= Window {
		w.warned = now
		notify = w.OnHidden
	}
	w.mu.Unlock()
	if notify != nil {
		notify(*r)
	}
}

// Report returns nil while things look normal.
func (w *Watch) Report() *Report {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.report(w.clock())
}

func (w *Watch) report(now time.Time) *Report {
	w.private = keep(w.private, now)
	w.public = keep(w.public, now)
	if len(w.private) < Threshold {
		return nil
	}
	r := &Report{Private: len(w.private), Public: len(w.public), LastIP: w.lastPrivate.String(), Since: w.private[0].Unix()}
	if w.Gateway != nil {
		if gw := w.Gateway(); gw != nil && gw.Equal(w.lastPrivate) {
			r.Gateway = true
		}
	}
	return r
}

// keep drops timestamps older than Window and caps the slice.
func keep(ts []time.Time, now time.Time) []time.Time {
	cut := now.Add(-Window)
	i := 0
	for i < len(ts) && ts[i].Before(cut) {
		i++
	}
	ts = ts[i:]
	if len(ts) > maxKept {
		ts = ts[len(ts)-maxKept:]
	}
	return ts
}

func isPrivate(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
}

// DefaultGateway reads the IPv4 default gateway from /proc/net/route. It
// returns nil where that file doesn't exist.
func DefaultGateway() net.IP {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseRoute(f)
}

func parseRoute(f io.Reader) net.IP {
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// Iface Destination Gateway Flags ...
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		// The kernel prints the address in host (little-endian) order.
		return net.IPv4(b[3], b[2], b[1], b[0])
	}
	return nil
}
