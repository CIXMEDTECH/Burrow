package webmail

import (
	"bytes"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	gmutil "github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

// Mail written in the web client is Markdown. It goes out as
// multipart/alternative: the source as the text/plain part (Markdown reads
// fine as plain text) and the rendered HTML with inline styles, which is
// what mail clients keep.
//
// Two parts of a message are not the writer's own Markdown and are shown
// exactly as they are: the quoted message under a reply (from the
// "... 写道：" line on) and a forwarded message (from the "转发的邮件"
// line on). Plain mail often contains *, _, # or <...> that Markdown
// would otherwise eat. A line "-- " starts the signature, shown in grey.

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.CJK),
	goldmark.WithRendererOptions(
		gmhtml.WithHardWraps(), // a new line is a new line, as people expect in mail
		gmhtml.WithXHTML(),
		renderer.WithNodeRenderers(gmutil.Prioritized(literalTags{}, 100)),
	),
)

// literalTags shows HTML typed into the message as text: "<b>" stays
// "<b>" instead of silently disappearing.
type literalTags struct{}

func (literalTags) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindRawHTML, func(w gmutil.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			segs := n.(*ast.RawHTML).Segments
			for i := 0; i < segs.Len(); i++ {
				seg := segs.At(i)
				w.WriteString(html.EscapeString(string(seg.Value(src))))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	reg.Register(ast.KindHTMLBlock, func(w gmutil.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		b := n.(*ast.HTMLBlock)
		var text strings.Builder
		lines := b.Lines()
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			text.Write(seg.Value(src))
		}
		if b.HasClosure() {
			text.Write(b.ClosureLine.Value(src))
		}
		w.WriteString("<p>" + strings.ReplaceAll(html.EscapeString(strings.TrimRight(text.String(), "\n")), "\n", "<br/>\n") + "</p>\n")
		return ast.WalkSkipChildren, nil
	})
}

const (
	fontStack = `-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Microsoft YaHei","Helvetica Neue",Arial,sans-serif`
	monoStack = `SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace`
)

var tagStyle = map[string]string{
	"p":          "margin:0 0 12px",
	"h1":         "margin:20px 0 10px;font-size:22px;line-height:1.3;font-weight:600",
	"h2":         "margin:18px 0 8px;font-size:19px;line-height:1.35;font-weight:600",
	"h3":         "margin:16px 0 8px;font-size:17px;line-height:1.4;font-weight:600",
	"h4":         "margin:14px 0 6px;font-size:15px;font-weight:600",
	"h5":         "margin:12px 0 6px;font-size:15px;font-weight:600",
	"h6":         "margin:12px 0 6px;font-size:15px;font-weight:600;color:#515154",
	"ul":         "margin:0 0 12px;padding-left:24px",
	"ol":         "margin:0 0 12px;padding-left:24px",
	"li":         "margin:2px 0",
	"blockquote": "margin:0 0 12px;padding:0 0 0 12px;border-left:3px solid #d2d2d7;color:#515154",
	"pre":        "margin:0 0 12px;padding:12px;background:#f5f5f7;border-radius:8px;font-family:" + monoStack + ";font-size:13px;line-height:1.5;white-space:pre-wrap;word-break:break-word",
	"code":       "padding:1px 4px;background:#f5f5f7;border-radius:4px;font-family:" + monoStack + ";font-size:0.92em",
	"a":          "color:#1a73e0;text-decoration:underline",
	"table":      "margin:0 0 12px;border-collapse:collapse",
	"th":         "padding:6px 10px;border:1px solid #d2d2d7;background:#f5f5f7;font-weight:600;text-align:left",
	"td":         "padding:6px 10px;border:1px solid #d2d2d7",
	"hr":         "margin:16px 0;border:0;border-top:1px solid #d2d2d7",
	"img":        "max-width:100%;height:auto",
	"del":        "color:#6e6e73",
}

var (
	forwardLine = regexp.MustCompile(`^-{3,}\s*(转发的邮件|原始邮件|Forwarded message|Original Message)\s*-{3,}\s*$`)
	replyLine   = regexp.MustCompile(`(写道|wrote)\s*[:：]\s*$`)
	urlRE       = regexp.MustCompile(`https?://[^\s<>"'，。；！？、）]+`)
)

// splitMarkdown separates what the user wrote (Markdown) from the quoted
// or forwarded message at the end (shown as is).
func splitMarkdown(lines []string) (own, tail []string) {
	for i, l := range lines {
		if forwardLine.MatchString(strings.TrimSpace(l)) {
			return lines[:i], lines[i:]
		}
		if !strings.HasPrefix(l, ">") && replyLine.MatchString(l) && i+1 < len(lines) && strings.HasPrefix(lines[i+1], ">") {
			return lines[:i], lines[i:]
		}
	}
	return lines, nil
}

// splitSignature separates the signature (after a "-- " line).
func splitSignature(lines []string) (body, sig []string) {
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimRight(lines[i], "\t"); l == "-- " || l == "--" {
			return lines[:i], lines[i+1:]
		}
	}
	return lines, nil
}

// MarkdownToHTML renders the message body as a complete HTML document.
func MarkdownToHTML(src string) string {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(strings.TrimRight(src, "\n"), "\n")
	own, tail := splitMarkdown(lines)
	body, sig := splitSignature(own)

	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>`)
	b.WriteString(`<body><div style="font-family:` + html.EscapeString(fontStack) + `;font-size:15px;line-height:1.6;color:#1d1d1f;word-wrap:break-word">`)
	b.WriteString(renderMarkdown(strings.Join(body, "\n")))
	if len(sig) > 0 {
		b.WriteString(`<div style="margin-top:16px;color:#6e6e73;font-size:14px">-- <br/>`)
		b.WriteString(renderMarkdown(strings.Join(sig, "\n")))
		b.WriteString(`</div>`)
	}
	if len(tail) > 0 {
		b.WriteString(`<div style="margin-top:16px">`)
		b.WriteString(literalHTML(tail))
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func renderMarkdown(src string) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return "<p>" + textToHTML(src) + "</p>"
	}
	return styleHTML(buf.String())
}

// styleHTML adds inline styles to rendered Markdown, keeps only safe link
// and image addresses and turns task list boxes into characters (mail
// clients drop form controls).
func styleHTML(s string) string {
	z := xhtml.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	inPre := 0
	for {
		tt := z.Next()
		switch tt {
		case xhtml.ErrorToken:
			return b.String()
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			t := z.Token()
			if t.Data == "input" {
				box := "☐"
				for _, a := range t.Attr {
					if a.Key == "checked" {
						box = "☑"
					}
				}
				b.WriteString(box)
				continue
			}
			if t.Data == "pre" && tt == xhtml.StartTagToken {
				inPre++
			}
			style := tagStyle[t.Data]
			if t.Data == "code" && inPre > 0 {
				style = "font-family:" + monoStack
			}
			attrs := t.Attr[:0]
			for _, a := range t.Attr {
				switch {
				case a.Key == "style":
					// Table alignment from the Markdown.
					if strings.HasPrefix(a.Val, "text-align:") {
						style += ";" + a.Val
					}
				case a.Key == "href" && !safeURL(a.Val, false):
				case a.Key == "src" && !safeURL(a.Val, true):
				case a.Key == "class" || a.Key == "id":
				default:
					attrs = append(attrs, a)
				}
			}
			if t.Data == "a" {
				attrs = append(attrs, xhtml.Attribute{Key: "target", Val: "_blank"}, xhtml.Attribute{Key: "rel", Val: "noopener"})
			}
			if style != "" {
				attrs = append(attrs, xhtml.Attribute{Key: "style", Val: style})
			}
			t.Attr = attrs
			b.WriteString(t.String())
		case xhtml.EndTagToken:
			t := z.Token()
			if t.Data == "pre" && inPre > 0 {
				inPre--
			}
			b.WriteString(t.String())
		default:
			b.Write(z.Raw())
		}
	}
}

func safeURL(u string, image bool) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
		return true
	}
	if image {
		return strings.HasPrefix(l, "cid:")
	}
	return strings.HasPrefix(l, "mailto:") || strings.HasPrefix(l, "tel:") || strings.HasPrefix(l, "#")
}

// literalHTML shows lines exactly as written: "> " quoting becomes nested
// blockquotes, web addresses become links, nothing else is interpreted.
func literalHTML(lines []string) string {
	var b strings.Builder
	depth := 0
	for _, l := range lines {
		d := 0
		rest := l
		for {
			t := strings.TrimLeft(rest, " ")
			if !strings.HasPrefix(t, ">") || len(rest)-len(t) > 3 {
				break
			}
			d++
			rest = strings.TrimPrefix(t[1:], " ")
		}
		for depth < d {
			b.WriteString(`<blockquote style="` + tagStyle["blockquote"] + `">`)
			depth++
		}
		for depth > d {
			b.WriteString(`</blockquote>`)
			depth--
		}
		b.WriteString(textToHTML(rest))
		b.WriteString("<br/>")
	}
	for ; depth > 0; depth-- {
		b.WriteString(`</blockquote>`)
	}
	return b.String()
}

// textToHTML escapes text and links web addresses in it.
func textToHTML(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range urlRE.FindAllStringIndex(s, -1) {
		b.WriteString(html.EscapeString(s[last:m[0]]))
		u := strings.TrimRight(s[m[0]:m[1]], ".,;:!?)")
		b.WriteString(`<a href="` + html.EscapeString(u) + `" target="_blank" rel="noopener" style="` + tagStyle["a"] + `">` + html.EscapeString(u) + `</a>`)
		last = m[0] + len(u)
	}
	b.WriteString(html.EscapeString(s[last:]))
	return strings.ReplaceAll(b.String(), "\n", "<br/>")
}
