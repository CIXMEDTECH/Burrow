package dnscheck

import (
	"net"
	"testing"
)

func TestExpectedPTR(t *testing.T) {
	p := Params{
		Domain: "example.com", Primary: true, MailHost: "mail.example.com", WebHost: "mailbox.example.com",
		IPv4: net.ParseIP("203.0.113.25"), IPv6: net.ParseIP("2001:db8::25"),
	}
	ptrs := func() map[string]Record {
		out := map[string]Record{}
		for _, r := range Expected(p) {
			if r.Type == "PTR" {
				out[r.FQDN] = r
			}
		}
		return out
	}
	got := ptrs()
	v4, v6 := got["203.0.113.25"], got["2001:db8::25"]
	if v4.Value != "mail.example.com" || !v4.Manual || v4.Required {
		t.Errorf("IPv4 PTR: %+v", v4)
	}
	if v6.Value != "mail.example.com" || !v6.Manual || v6.Required {
		t.Errorf("IPv6 PTR while sending over IPv4: %+v", v6)
	}
	p.OutboundIPv6 = true
	if v6 := ptrs()["2001:db8::25"]; !v6.Required {
		t.Errorf("IPv6 PTR while sending over IPv6 should be required: %+v", v6)
	}
	p.IPv6 = nil
	if _, ok := ptrs()["2001:db8::25"]; ok || len(ptrs()) != 1 {
		t.Errorf("PTRs without IPv6: %v", ptrs())
	}
}
