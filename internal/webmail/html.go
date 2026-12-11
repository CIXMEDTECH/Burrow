package webmail

import (
	"strings"

	xhtml "golang.org/x/net/html"
)

// HTML mail is shown in a sandboxed iframe with its own Content Security
// Policy (see the web package): scripts, forms, frames and plugins never
// run, and remote images load only when the reader asks for them. The
// rewriting here is only cosmetic on top of that: inline (cid:) images are
// embedded, and tags that would do nothing are dropped.

var blockBreak = map[string]bool{
	"p": true, "div": true, "tr": true, "li": true, "ul": true, "ol": true, "table": true, "blockquote": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true, "pre": true, "section": true,
	"article": true, "header": true, "footer": true, "dd": true, "dt": true,
}

// HTMLToText turns an HTML body into readable plain text.
func HTMLToText(s string) string {
	z := xhtml.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	pre := 0
	for {
		tt := z.Next()
		switch tt {
		case xhtml.ErrorToken:
			return tidyText(b.String())
		case xhtml.TextToken:
			if skip > 0 {
				continue
			}
			t := string(z.Text())
			if pre == 0 {
				t = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(t)
			}
			b.WriteString(t)
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, _ := z.TagName()
			switch n := string(name); {
			case n == "style" || n == "script" || n == "title":
				if tt == xhtml.StartTagToken {
					skip++
				}
			case n == "br":
				b.WriteByte('\n')
			case n == "pre":
				pre++
				b.WriteByte('\n')
			case n == "td" || n == "th":
				b.WriteByte(' ')
			case blockBreak[n]:
				b.WriteByte('\n')
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			switch n := string(name); {
			case n == "style" || n == "script" || n == "title":
				if skip > 0 {
					skip--
				}
			case n == "pre":
				if pre > 0 {
					pre--
				}
				b.WriteByte('\n')
			case blockBreak[n]:
				b.WriteByte('\n')
			}
		}
	}
}

// tidyText collapses spaces within lines and runs of blank lines.
func tidyText(s string) string {
	s = strings.ReplaceAll(s, " ", " ")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			blank++
			if blank > 1 || len(out) == 0 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// dropped are elements that cannot work inside the sandbox anyway.
var dropped = map[string]bool{
	"script": true, "base": true, "link": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true,
}

func isRemote(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "//")
}

func hasRemoteURL(css string) bool {
	css = strings.ToLower(css)
	if strings.Contains(css, "@import") {
		return true
	}
	for {
		i := strings.Index(css, "url(")
		if i < 0 {
			return false
		}
		css = css[i+4:]
		if isRemote(strings.Trim(strings.TrimSpace(css), `'"`)) {
			return true
		}
	}
}

// HTMLDocument returns the HTML body as a complete document for the
// sandboxed reading frame, and whether it refers to remote images or
// styles (which the frame blocks unless the reader allows them).
func (m *Message) HTMLDocument() (doc string, remote bool) {
	cids := map[string]string{}
	for _, a := range m.Attachments {
		if a.ContentID != "" && strings.HasPrefix(a.ContentType, "image/") && a.Size <= 10<<20 {
			uri := dataURI(a.ContentType, m.parts[a.Part])
			cids[a.ContentID] = uri
			cids[strings.ToLower(a.ContentID)] = uri
		}
	}
	var out strings.Builder
	z := xhtml.NewTokenizer(strings.NewReader(m.HTML))
	skip := 0
	inStyle := false
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		raw := z.Raw()
		switch tt {
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			tok := z.Token()
			if dropped[tok.Data] {
				if tok.Data == "script" && tt == xhtml.StartTagToken {
					skip++
				}
				continue
			}
			if tok.Data == "meta" {
				refresh := false
				for _, a := range tok.Attr {
					if a.Key == "http-equiv" && !strings.EqualFold(a.Val, "content-type") {
						refresh = true
					}
				}
				if refresh {
					continue
				}
			}
			if tok.Data == "style" && tt == xhtml.StartTagToken {
				inStyle = true
			}
			changed := false
			attrs := tok.Attr[:0]
			for _, a := range tok.Attr {
				switch {
				case strings.HasPrefix(a.Key, "on"):
					changed = true
					continue
				case a.Key == "src" || a.Key == "background" || a.Key == "poster":
					v := strings.TrimSpace(a.Val)
					if len(v) > 4 && strings.EqualFold(v[:4], "cid:") {
						id := strings.Trim(v[4:], "<>")
						if uri, ok := cids[id]; ok {
							a.Val = uri
						} else if uri, ok := cids[strings.ToLower(id)]; ok {
							a.Val = uri
						}
						changed = true
					} else if isRemote(v) {
						remote = true
					}
				case a.Key == "srcset":
					if strings.Contains(strings.ToLower(a.Val), "http") {
						remote = true
					}
				case a.Key == "style":
					if hasRemoteURL(a.Val) {
						remote = true
					}
				}
				attrs = append(attrs, a)
			}
			if changed {
				tok.Attr = attrs
				out.WriteString(tok.String())
			} else {
				out.Write(raw)
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			n := string(name)
			if dropped[n] {
				if n == "script" && skip > 0 {
					skip--
				}
				continue
			}
			if n == "style" {
				inStyle = false
			}
			out.Write(raw)
		case xhtml.TextToken:
			if skip > 0 {
				continue
			}
			if inStyle && hasRemoteURL(string(raw)) {
				remote = true
			}
			out.Write(raw)
		default:
			out.Write(raw)
		}
	}
	return `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><base target="_blank"><style>` +
		`html,body{margin:0;padding:0;background:#fff}` +
		`body{padding:16px 20px;color:#1d1d1f;font:15px/1.55 -apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC","Helvetica Neue","Microsoft YaHei",sans-serif;overflow-wrap:anywhere}` +
		`img{max-width:100%;height:auto}pre{white-space:pre-wrap}` +
		`blockquote{margin:0 0 0 4px;padding-left:12px;border-left:2px solid #d8d8de}` +
		`</style></head><body>` + out.String() + `</body></html>`, remote
}
