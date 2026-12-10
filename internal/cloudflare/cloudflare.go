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

const api = "https://api.cloudflare.com/client/v4"

// Client talks to the Cloudflare API with a scoped API token.
type Client struct {
	Token string
	HTTP  *http.Client
}

// New creates a client.
func New(token string) *Client {
	return &Client{Token: strings.TrimSpace(token), HTTP: &http.Client{Timeout: 20 * time.Second}}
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
	req, err := http.NewRequestWithContext(ctx, method, api+path, rd)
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
		return fmt.Errorf("cloudflare: HTTP %d", resp.StatusCode)
	}
	if !env.Success {
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (%d)", e.Message, e.Code))
		}
		if len(msgs) == 0 {
			msgs = append(msgs, fmt.Sprintf("HTTP %d", resp.StatusCode))
		}
		return errors.New("cloudflare: " + strings.Join(msgs, "; "))
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Verify checks that the token is valid.
func (c *Client) Verify(ctx context.Context) error {
	var r struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &r); err != nil {
		return err
	}
	if r.Status != "active" {
		return errors.New("cloudflare: token is " + r.Status)
	}
	return nil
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
	return nil, fmt.Errorf("cloudflare: 这个 token 看不到 %s 所在的域名（zone），请确认 token 有该域名的 DNS 编辑权限", domain)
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
