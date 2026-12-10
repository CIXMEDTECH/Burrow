package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/libdns/cloudflare"
	"github.com/libdns/libdns"

	"burrow/internal/dnscheck"
)

// fakeCloudflare mimics the parts of the API Burrow uses. Like the real
// one, /user/tokens/verify rejects account-owned tokens (cfat_), while
// zone and DNS endpoints accept both kinds of token.
type fakeCloudflare struct {
	mu      sync.Mutex
	tokens  map[string][]string // token -> zones it can see
	created []string            // "TYPE name content" of created records
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, result any, errs ...string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		var e []map[string]any
		for _, s := range errs {
			var code int
			var msg string
			fmt.Sscanf(s, "%d", &code)
			msg = s[strings.Index(s, " ")+1:]
			e = append(e, map[string]any{"code": code, "message": msg})
		}
		json.NewEncoder(w).Encode(map[string]any{"success": status < 400, "errors": e, "result": result})
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	zones, ok := f.tokens[tok]
	if !ok {
		reply(http.StatusBadRequest, nil, "1000 Invalid API Token")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	switch {
	case path == "/user/tokens/verify":
		if strings.HasPrefix(tok, "cfat_") {
			reply(http.StatusUnauthorized, nil, "1000 Invalid API Token")
			return
		}
		reply(http.StatusOK, map[string]string{"status": "active"})
	case path == "/zones":
		var out []map[string]string
		for _, z := range zones {
			// The real API accepts the name with or without the root dot
			// (libdns/cloudflare sends "example.com.").
			if z == strings.TrimSuffix(r.URL.Query().Get("name"), ".") {
				out = append(out, map[string]string{"id": "zone-" + z, "name": z})
			}
		}
		reply(http.StatusOK, out)
	case strings.HasSuffix(path, "/dns_records") && r.Method == http.MethodGet:
		reply(http.StatusOK, []any{})
	case strings.HasSuffix(path, "/dns_records") && r.Method == http.MethodPost:
		var rec map[string]any
		json.NewDecoder(r.Body).Decode(&rec)
		f.mu.Lock()
		f.created = append(f.created, fmt.Sprintf("%v %v %v", rec["type"], rec["name"], rec["content"]))
		f.mu.Unlock()
		rec["id"] = "rec1"
		reply(http.StatusOK, rec)
	default:
		reply(http.StatusNotFound, nil, "7003 Could not route to "+path)
	}
}

func newFake(t *testing.T) (*fakeCloudflare, string) {
	f := &fakeCloudflare{tokens: map[string][]string{
		"cfat_account-token": {"example.com"},
		"cfut_user-token":    {"example.com"},
		"cfat_other-zone":    {"example.org"},
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv.URL + "/client/v4"
}

func TestCheckAcceptsUserAndAccountTokens(t *testing.T) {
	_, base := newFake(t)
	ctx := context.Background()
	for _, tok := range []string{"cfat_account-token", "cfut_user-token", "  cfat_account-token\n"} {
		c := New(tok)
		c.Base = base
		z, err := c.Check(ctx, "example.com")
		if err != nil || z.ID != "zone-example.com" {
			t.Errorf("Check(%q) = %+v, %v", tok, z, err)
		}
	}
}

func TestCheckExplainsFailures(t *testing.T) {
	_, base := newFake(t)
	ctx := context.Background()
	for tok, want := range map[string]string{
		"cfat_wrong-token": "不接受这个令牌",
		"cfat_other-zone":  "看不到 example.com",
		"cfk_global-key":   "Global API Key",
		"cfat_a b":         "空格",
		"":                 "请填写",
	} {
		c := New(tok)
		c.Base = base
		if _, err := c.Check(ctx, "example.com"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Check(%q) error = %v, want it to mention %q", tok, err, want)
		}
	}
}

func TestApplyWithAccountToken(t *testing.T) {
	f, base := newFake(t)
	c := New("cfat_account-token")
	c.Base = base
	recs := dnscheck.Expected(dnscheck.Params{Domain: "example.com", MailHost: "mail.example.com"})
	for _, r := range c.Apply(context.Background(), recs) {
		if r.Action == "failed" {
			t.Errorf("%s %s failed: %s", r.Type, r.Name, r.Detail)
		}
	}
	if len(f.created) == 0 {
		t.Fatal("no records created")
	}
}

// rewrite sends libdns/cloudflare's requests to the fake server.
type rewrite struct{ base *url.URL }

func (rw rewrite) Do(r *http.Request) (*http.Response, error) {
	r.URL.Scheme, r.URL.Host = rw.base.Scheme, rw.base.Host
	return http.DefaultClient.Do(r)
}

// Certificates use libdns/cloudflare for DNS validation; it must work with
// account tokens too.
func TestCertificateDNSProviderWithAccountToken(t *testing.T) {
	f, base := newFake(t)
	u, _ := url.Parse(base)
	p := &cloudflare.Provider{APIToken: "cfat_account-token", HTTPClient: rewrite{u}}
	_, err := p.AppendRecords(context.Background(), "example.com.", []libdns.Record{
		libdns.TXT{Name: "_acme-challenge.mail", Text: "challenge"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.created) != 1 || !strings.Contains(f.created[0], "_acme-challenge.mail") {
		t.Fatalf("created: %v", f.created)
	}
}
