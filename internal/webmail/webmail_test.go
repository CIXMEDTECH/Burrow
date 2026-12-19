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

func TestMarkdownToHTML(t *testing.T) {
	src := "你好 **张三**，\n第二行\n\n- 一\n- [x] 完成\n\n```\ncode <b>\n```\n\n[链接](https://example.com) [坏](javascript:alert(1)) <script>x</script>\n\n-- \n小红 _产品_\n\n2026年12月19日 15:00，李四 <li@example.com> 写道：\n> 原文 *不是强调* <tag>\n> > 更早 https://a.example/x?y=1&z=2\n"
	out := MarkdownToHTML(src)
	for _, want := range []string{
		"<strong", "张三</strong>", "第二行", "<br", "<ul", "☑ 完成", "&lt;script&gt;x&lt;/script&gt;",
		"code &lt;b&gt;", `href="https://example.com"`, "color:#6e6e73", "小红 <em",
		"原文 *不是强调* &lt;tag&gt;", "<blockquote", `href="https://a.example/x?y=1&amp;z=2"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, bad := range []string{"javascript:", "<script", "<input", "omitted"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected %q in\n%s", bad, out)
		}
	}
	if strings.Count(out, "<blockquote") != 2 {
		t.Errorf("want 2 nested blockquotes:\n%s", out)
	}
}

func TestBuildAlternative(t *testing.T) {
	for _, files := range [][]File{nil, {{Name: "a.txt", ContentType: "text/plain", Data: []byte("hi")}}} {
		d := &Draft{From: Address{Address: "a@example.com"}, To: []Address{{Address: "b@example.com"}}, Subject: "s", Text: "**粗体**", Files: files}
		d.HTML = MarkdownToHTML(d.Text)
		raw, err := d.Build()
		if err != nil {
			t.Fatal(err)
		}
		m := Parse(raw)
		if !strings.Contains(m.HTML, "<strong") || !strings.Contains(m.Text, "**粗体**") {
			t.Fatalf("files=%d: html=%q text=%q\n%s", len(files), m.HTML, m.Text, raw)
		}
		if len(files) > 0 && len(m.Attachments) != 1 {
			t.Fatalf("attachments: %+v", m.Attachments)
		}
	}
}
