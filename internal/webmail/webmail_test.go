package webmail

import (
	"strings"
	"testing"
)

func TestDraftRoundTrip(t *testing.T) {
	to, err := ParseAddresses([]string{"张三 <zhang@example.com>，li@example.com; wang@example.com"})
	if err != nil || len(to) != 3 || to[0].Name != "张三" || to[1].Address != "li@example.com" {
		t.Fatalf("ParseAddresses: %v %+v", err, to)
	}
	if _, err := ParseAddresses([]string{"not an address"}); err == nil {
		t.Error("bad address accepted")
	}
	d := &Draft{
		From: Address{Name: "红", Address: "red@example.com"}, To: to[:1], Cc: to[1:2],
		Subject: "季度报告：第四季度", Text: "你好\n这是正文。\n",
		InReplyTo: []string{"a@x"}, References: []string{"r@x", "a@x"},
		Files: []File{{Name: "报告 2026.pdf", ContentType: "application/pdf", Data: []byte("%PDF-1.4")}},
	}
	raw, err := d.Build()
	if err != nil {
		t.Fatal(err)
	}
	m := Parse(raw)
	if m.Subject != d.Subject || m.From.Name != "红" || len(m.To) != 1 || m.To[0].Name != "张三" || len(m.Cc) != 1 {
		t.Errorf("envelope: %+v", m.Envelope)
	}
	if strings.TrimSpace(m.Text) != "你好\n这是正文。" {
		t.Errorf("text: %q", m.Text)
	}
	if len(m.InReplyTo) != 1 || m.InReplyTo[0] != "a@x" || len(m.References) != 2 {
		t.Errorf("threading: %v %v", m.InReplyTo, m.References)
	}
	a, body, ok := m.Part(m.Attachments[0].Part)
	if !ok || a.Filename != "报告 2026.pdf" || string(body) != "%PDF-1.4" || !m.HasAttachments() {
		t.Errorf("attachment: %+v %q", a, body)
	}
	if bcc := BccHeader([]Address{{Name: "秘密", Address: "s@example.com"}}); !strings.HasPrefix(bcc, "Bcc: ") || !strings.HasSuffix(bcc, "\r\n") || strings.Contains(bcc, "秘密") {
		t.Errorf("bcc header: %q", bcc)
	}
}

func TestHTMLToText(t *testing.T) {
	got := HTMLToText(`<html><head><style>p{color:red}</style><title>x</title></head><body><p>Hello&nbsp;<b>world</b></p><div>Line&amp;2<br>Line 3</div><script>bad()</script></body></html>`)
	if got != "Hello world\n\nLine&2\nLine 3" {
		t.Errorf("got %q", got)
	}
}
