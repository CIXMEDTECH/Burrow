// Package cloudflare writes Burrow's DNS records through the Cloudflare API,
// so users do not have to copy them by hand.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"burrow/internal/dnscheck"
)

// DefaultBase is the Cloudflare API endpoint.
const DefaultBase = "https://api.cloudflare.com/client/v4"

// Client talks to the Cloudflare API with a scoped API token. Both user
// tokens and account-owned tokens (prefix cfat_) work: Burrow only uses
// zone endpoints, which accept either, and never needs the account ID.
type Client struct {
	Token string
	HTTP  *http.Client
	Base  string // API endpoint; DefaultBase if empty (tests)
}

// New creates a client.
func New(token string) *Client {
	return &Client{Token: strings.TrimSpace(token), HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// APIError is an unsuccessful Cloudflare API response.
type APIError struct {
	Status int
	Codes  []int
	Msg    string
}

func (e *APIError) Error() string { return "cloudflare: " + e.Msg }

// Auth reports whether Cloudflare refused the token itself.
func (e *APIError) Auth() bool {
	if e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden {
		return true
	}
	for _, c := range e.Codes {
		switch c {
		case 1000, 6003, 6111, 9106, 9109, 10000, 10001:
			// Invalid API token, invalid/missing auth headers,
			// unauthorized, authentication error.
			return true
		}
	}
	return false
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	base := c.Base
	if base == "" {
		base = DefaultBase
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return &APIError{Status: resp.StatusCode, Msg: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	if !env.Success {
		ae := &APIError{Status: resp.StatusCode}
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (%d)", e.Message, e.Code))
			ae.Codes = append(ae.Codes, e.Code)
		}
		if len(msgs) == 0 {
			msgs = append(msgs, fmt.Sprintf("HTTP %d", resp.StatusCode))
		}
		ae.Msg = strings.Join(msgs, "; ")
		return ae
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Check makes sure the token can manage the DNS of domain and returns its
// zone. It deliberately doesn't call a token "verify" endpoint: user tokens
// verify at /user/tokens/verify, but account-owned tokens only at
// /accounts/{account_id}/tokens/verify, which would need the account ID.
// Looking the zone up works for both and is what Burrow needs anyway.
func (c *Client) Check(ctx context.Context, domain string) (*Zone, error) {
	switch {
	case c.Token == "":
		return nil, errors.New("请填写 Cloudflare API 令牌")
	case strings.HasPrefix(c.Token, "cfk_"):
		return nil, errors.New("这是 Global API Key，不是 API 令牌。请在 Cloudflare 的“API 令牌”页面新建一个令牌")
	case strings.ContainsAny(c.Token, " \t\r\n"):
		return nil, errors.New("令牌中间有空格或换行，请重新复制")
	}
	z, err := c.FindZone(ctx, domain)
	var ae *APIError
	if errors.As(err, &ae) && ae.Auth() {
		return nil, fmt.Errorf("Cloudflare 不接受这个令牌（%s）。请确认令牌复制完整、没有过期或被停用，并且权限里有“区域 → DNS → 编辑”、区域资源包含 %s。用户令牌和账户令牌（cfat_ 开头）都可以用，不需要账户 ID", ae.Msg, domain)
	}
	return z, err
}

// Zone is a Cloudflare zone.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FindZone finds the zone that contains domain.
func (c *Client) FindZone(ctx context.Context, domain string) (*Zone, error) {
	labels := strings.Split(strings.TrimSuffix(domain, "."), ".")
	for i := 0; i < len(labels)-1; i++ {
		name := strings.Join(labels[i:], ".")
		var zones []Zone
		if err := c.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(name), nil, &zones); err != nil {
			return nil, err
		}
		if len(zones) > 0 {
			return &zones[0], nil
		}
	}
	return nil, fmt.Errorf("令牌有效，但看不到 %s 所在的域名。创建令牌时，区域资源要包含这个域名，权限要有“区域 → DNS → 编辑”和“区域 → 区域 → 读取”", domain)
}

// DNSRecord is a Cloudflare DNS record.
type DNSRecord struct {
	ID       string         `json:"id,omitempty"`
	Type     string         `json:"type"`
	Name     string         `json:"name"`
	Content  string         `json:"content,omitempty"`
	TTL      int            `json:"ttl"`
	Priority *int           `json:"priority,omitempty"`
	Proxied  *bool          `json:"proxied,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
}

func (c *Client) list(ctx context.Context, zoneID, typ, name string) ([]DNSRecord, error) {
	var out []DNSRecord
	q := url.Values{"type": {typ}, "name": {name}, "per_page": {"100"}}
	err := c.do(ctx, http.MethodGet, "/zones/"+zoneID+"/dns_records?"+q.Encode(), nil, &out)
	return out, err
}

// Result reports what Apply did for one record.
type Result struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Action string `json:"action"` // created, updated, unchanged, skipped, failed
	Detail string `json:"detail,omitempty"`
}

// Apply creates or fixes the given records in Cloudflare. It never deletes
// records; conflicting ones are reported.
func (c *Client) Apply(ctx context.Context, recs []dnscheck.Record) []Result {
	var out []Result
	zones := map[string]*Zone{}
	for _, r := range recs {
		res := Result{Type: r.Type, Name: r.FQDN}
		if r.Manual {
			res.Action = "skipped"
			res.Detail = "PTR 需要在 VPS 服务商后台设置"
			out = append(out, res)
			continue
		}
		var zone *Zone
		for zn, z := range zones {
			if r.FQDN == zn || strings.HasSuffix(r.FQDN, "."+zn) {
				zone = z
			}
		}
		if zone == nil {
			z, err := c.FindZone(ctx, r.FQDN)
			if err != nil {
				res.Action, res.Detail = "failed", err.Error()
				out = append(out, res)
				continue
			}
			zones[z.Name] = z
			zone = z
		}
		action, detail, err := c.applyOne(ctx, zone.ID, r)
		if err != nil {
			res.Action, res.Detail = "failed", err.Error()
		} else {
			res.Action, res.Detail = action, detail
		}
		out = append(out, res)
	}
	return out
}

func (c *Client) applyOne(ctx context.Context, zoneID string, r dnscheck.Record) (string, string, error) {
	existing, err := c.list(ctx, zoneID, r.Type, r.FQDN)
	if err != nil {
		return "", "", err
	}
	switch r.Type {
	case "A", "AAAA":
		// The mail hostname must never be proxied. The web hostname gets
		// the orange cloud when the user chose Cloudflare access, and an
		// orange cloud the user turned on is otherwise left alone.
		proxied := r.Proxy
		want := DNSRecord{Type: r.Type, Name: r.FQDN, Content: r.Value, TTL: 1, Proxied: &proxied}
		if len(existing) == 0 {
			return "created", "", c.do(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", want, nil)
		}
		for _, e := range existing {
			on := e.Proxied != nil && *e.Proxied
			if e.Content == r.Value && (on == r.Proxy || (r.ProxyOK && on)) {
				return "unchanged", "", nil
			}
		}
		e := existing[0]
		if r.ProxyOK && e.Proxied != nil && *e.Proxied {
			proxied = true
		}
		detail := "原值 " + e.Content
		if e.Content == r.Value {
			detail = map[bool]string{true: "已打开 Cloudflare 代理", false: "已关闭 Cloudflare 代理"}[proxied]
		}
		return "updated", detail, c.do(ctx, http.MethodPut, "/zones/"+zoneID+"/dns_records/"+e.ID, want, nil)
	case "MX":
		for _, e := range existing {
			if strings.EqualFold(strings.TrimSuffix(e.Content, "."), r.Value) {
				return "unchanged", "", nil
			}
		}
		p := r.Priority
		want := DNSRecord{Type: "MX", Name: r.FQDN, Content: r.Value, TTL: 1, Priority: &p}
		detail := ""
		if len(existing) > 0 {
			detail = fmt.Sprintf("另有 %d 条旧 MX 记录未删除，请确认是否还需要", len(existing))
		}
		return "created", detail, c.do(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", want, nil)
	case "TXT":
		prefix := strings.ToLower(strings.SplitN(r.Value, ";", 2)[0])
		if strings.HasPrefix(r.Value, "v=spf1") {
			prefix = "v=spf1"
		}
		var match *DNSRecord
		for i, e := range existing {
			if strings.HasPrefix(strings.ToLower(strings.Trim(e.Content, `"`)), prefix) {
				match = &existing[i]
				break
			}
		}
		want := DNSRecord{Type: "TXT", Name: r.FQDN, Content: r.Value, TTL: 1}
		if match == nil {
			return "created", "", c.do(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", want, nil)
		}
		cur := strings.Trim(match.Content, `"`)
		switch {
		case prefix == "v=spf1":
			if r.Status == "ok" || hasMX(cur) {
				return "unchanged", "", nil
			}
			want.Content = strings.Replace(cur, "v=spf1", "v=spf1 mx", 1)
			return "updated", "在原有 SPF 中加入了 mx", c.do(ctx, http.MethodPut, "/zones/"+zoneID+"/dns_records/"+match.ID, want, nil)
		case prefix == "v=dmarc1":
			return "unchanged", "已有 DMARC 记录，保持不变", nil
		default:
			if cur == r.Value {
				return "unchanged", "", nil
			}
			return "updated", "", c.do(ctx, http.MethodPut, "/zones/"+zoneID+"/dns_records/"+match.ID, want, nil)
		}
	case "SRV":
		f := strings.Fields(r.Value)
		prio, _ := strconv.Atoi(f[0])
		weight, _ := strconv.Atoi(f[1])
		port, _ := strconv.Atoi(f[2])
		for _, e := range existing {
			if t, ok := e.Data["target"].(string); ok && strings.EqualFold(t, f[3]) {
				return "unchanged", "", nil
			}
		}
		want := DNSRecord{Type: "SRV", Name: r.FQDN, TTL: 1, Data: map[string]any{
			"priority": prio, "weight": weight, "port": port, "target": f[3],
		}}
		return "created", "", c.do(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", want, nil)
	}
	return "skipped", "", nil
}

func hasMX(spf string) bool {
	for _, t := range strings.Fields(strings.ToLower(spf)) {
		if t == "mx" || t == "+mx" {
			return true
		}
	}
	return false
}
