package auth

import (
	"net"
	"sort"
	"sync"
	"time"

	"burrow/internal/util"
)

// Limiter bans IP addresses after repeated authentication failures.
type Limiter struct {
	mu        sync.Mutex
	failures  map[string][]time.Time
	bans      map[string]Ban
	Threshold func() int           // failures before a ban
	BanFor    func() time.Duration // ban duration
	Window    time.Duration
	OnBan     func(b Ban)
}

// Ban is an active ban.
type Ban struct {
	IP     string    `json:"ip"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
	Count  int       `json:"count"`
}

// NewLimiter creates a limiter.
func NewLimiter() *Limiter {
	l := &Limiter{
		failures:  map[string][]time.Time{},
		bans:      map[string]Ban{},
		Threshold: func() int { return 10 },
		BanFor:    func() time.Duration { return 30 * time.Minute },
		Window:    15 * time.Minute,
	}
	go l.gc()
	return l
}

func key(ip net.IP) string {
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	// Ban whole /64s for IPv6: one host usually owns one.
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// Banned reports whether ip is currently banned.
func (l *Limiter) Banned(ip net.IP) bool {
	k := key(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.bans[k]
	if !ok {
		return false
	}
	if time.Now().After(b.Until) {
		delete(l.bans, k)
		return false
	}
	return true
}

// Fail records a failed login from ip and returns true if ip is now banned.
func (l *Limiter) Fail(ip net.IP, reason string) bool {
	// Private addresses are usually Docker's proxy standing in for many
	// real clients; banning it would lock everyone out.
	if util.IsPrivateIP(ip) {
		return false
	}
	k := key(ip)
	now := time.Now()
	l.mu.Lock()
	list := append(l.failures[k], now)
	cut := now.Add(-l.Window)
	i := 0
	for i < len(list) && list[i].Before(cut) {
		i++
	}
	list = list[i:]
	l.failures[k] = list
	var ban *Ban
	if len(list) >= l.Threshold() {
		b := Ban{IP: k, Until: now.Add(l.BanFor()), Reason: reason, Count: len(list)}
		l.bans[k] = b
		delete(l.failures, k)
		ban = &b
	}
	l.mu.Unlock()
	if ban != nil && l.OnBan != nil {
		l.OnBan(*ban)
	}
	return ban != nil
}

// Success clears failures for ip.
func (l *Limiter) Success(ip net.IP) {
	l.mu.Lock()
	delete(l.failures, key(ip))
	l.mu.Unlock()
}

// Bans returns active bans.
func (l *Limiter) Bans() []Ban {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	var out []Ban
	for k, b := range l.bans {
		if now.After(b.Until) {
			delete(l.bans, k)
			continue
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until.After(out[j].Until) })
	return out
}

// Unban lifts a ban.
func (l *Limiter) Unban(ip string) {
	l.mu.Lock()
	delete(l.bans, ip)
	delete(l.failures, ip)
	l.mu.Unlock()
}

func (l *Limiter) gc() {
	for range time.Tick(5 * time.Minute) {
		l.mu.Lock()
		cut := time.Now().Add(-l.Window)
		for k, list := range l.failures {
			if len(list) == 0 || list[len(list)-1].Before(cut) {
				delete(l.failures, k)
			}
		}
		now := time.Now()
		for k, b := range l.bans {
			if now.After(b.Until) {
				delete(l.bans, k)
			}
		}
		l.mu.Unlock()
	}
}
