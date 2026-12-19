package store

import (
	"context"
	"strconv"
	"strings"
)

// Setting keys. All runtime configuration is stored here.
const (
	KeySetupDone     = "setup.done"
	KeySetupToken    = "setup.token"
	KeySetupStep     = "setup.step"
	KeyPrimaryDomain = "domain.primary"
	KeyMailHost      = "host.mail"
	// Extra names for the mail ports, e.g. imap.example.com and
	// smtp.example.com left over from a previous mail server, so that
	// devices set up with them keep working. Comma separated.
	KeyMailHostAliases = "host.mail_aliases"
	KeyWebHost         = "host.web"
	KeyACMECA          = "acme.ca" // "production" or "staging"
	KeyACMEEmail       = "acme.email"
	KeyCFToken         = "cloudflare.token"
	KeyMaxMessageMB    = "smtp.max_message_mb"
	KeyPublicIPv4      = "net.ipv4"
	KeyPublicIPv6      = "net.ipv6"
	KeyBanThreshold    = "security.ban_threshold"
	KeyBanMinutes      = "security.ban_minutes"
	KeySecret          = "install.secret"
	KeyDefaultQuota    = "mailbox.default_quota_mb"
	// How browsers reach the web console: ProxyDirect, ProxyCloudflare or
	// ProxyCustom. Only affects the web console, never the mail ports.
	KeyProxyMode      = "web.proxy_mode"
	KeyTrustedProxies = "web.trusted_proxies" // for ProxyCustom
	// Send over IPv6 when the receiver supports it. Off by default: IPv6
	// sending needs a matching PTR and AAAA record or mail gets rejected.
	KeyOutboundIPv6 = "smtp.outbound_ipv6"
	// Hide from users that an admin opened their mailbox. Off by default:
	// users see each admin visit on their account page.
	KeyHideAdminAccess = "security.hide_admin_access"
)

// Web console access modes.
const (
	ProxyDirect     = "direct"     // browsers connect straight to Burrow
	ProxyCloudflare = "cloudflare" // through Cloudflare's proxy (orange cloud)
	ProxyCustom     = "proxy"      // through the user's own reverse proxy
)

// DefaultTrustedProxies covers a proxy on the same host or in the same
// Docker network.
const DefaultTrustedProxies = "127.0.0.0/8, ::1/128, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7"

// ProxyMode returns the web console access mode.
func (s *Store) ProxyMode() string {
	switch m := s.Get(KeyProxyMode); m {
	case ProxyCloudflare, ProxyCustom:
		return m
	}
	return ProxyDirect
}

// TrustedProxies returns the configured trusted proxy list as text.
func (s *Store) TrustedProxies() string {
	if v := s.Get(KeyTrustedProxies); v != "" {
		return v
	}
	return DefaultTrustedProxies
}

func (s *Store) loadSettings(ctx context.Context) error {
	rows, err := s.DB.Query(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return err
		}
		m[k] = v
	}
	s.settingsMu.Lock()
	s.settings = m
	s.settingsMu.Unlock()
	return rows.Err()
}

// Get returns a setting or "".
func (s *Store) Get(key string) string {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.settings[key]
}

// GetInt returns an integer setting, or def when unset or invalid.
func (s *Store) GetInt(key string, def int) int {
	v, err := strconv.Atoi(s.Get(key))
	if err != nil {
		return def
	}
	return v
}

// GetBool returns a boolean setting.
func (s *Store) GetBool(key string) bool { return s.Get(key) == "1" }

// Set stores a setting and notifies listeners.
func (s *Store) Set(ctx context.Context, key, value string) error {
	return s.SetMany(ctx, map[string]string{key: value})
}

// SetMany stores several settings in one transaction.
func (s *Store) SetMany(ctx context.Context, kv map[string]string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	for k, v := range kv {
		_, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v)
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.settingsMu.Lock()
	for k, v := range kv {
		s.settings[k] = v
	}
	listeners := append([]func(string){}, s.listeners...)
	s.settingsMu.Unlock()
	for k := range kv {
		for _, fn := range listeners {
			fn(k)
		}
	}
	return nil
}

// OnChange registers a callback run after a setting changes.
func (s *Store) OnChange(fn func(key string)) {
	s.settingsMu.Lock()
	s.listeners = append(s.listeners, fn)
	s.settingsMu.Unlock()
}

// SetupDone reports whether the setup wizard has finished.
func (s *Store) SetupDone() bool { return s.GetBool(KeySetupDone) }

// MailHost returns the mail hostname (MX / SMTP / IMAP).
func (s *Store) MailHost() string { return s.Get(KeyMailHost) }

// MailHostAliases returns the extra mail hostnames.
func (s *Store) MailHostAliases() []string {
	var out []string
	for _, h := range strings.FieldsFunc(s.Get(KeyMailHostAliases), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

// WebHost returns the web hostname.
func (s *Store) WebHost() string { return s.Get(KeyWebHost) }

// MaxMessageBytes returns the maximum accepted message size.
func (s *Store) MaxMessageBytes() int64 {
	return int64(s.GetInt(KeyMaxMessageMB, 50)) << 20
}
