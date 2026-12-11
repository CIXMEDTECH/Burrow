// Package webmail turns stored messages into what the web client shows
// (envelope, text, HTML, attachments) and builds outgoing messages.
package webmail

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"strconv"
	"strings"
	"unicode/utf8"

	gomessage "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // GBK, Big5, ISO-2022-JP, ... in old mail
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
)

// Address is a display name and an address.
type Address struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// String formats the address for a header or an input field.
func (a Address) String() string {
	ma := mail.Address{Name: a.Name, Address: a.Address}
	return ma.String()
}

// Envelope is the header information the web client shows.
type Envelope struct {
	From       *Address  `json:"from"`
	To         []Address `json:"to"`
	Cc         []Address `json:"cc"`
	Bcc        []Address `json:"bcc"`
	ReplyTo    []Address `json:"reply_to"`
	Subject    string    `json:"subject"`
	Date       int64     `json:"date"` // Unix seconds from the Date header, 0 if missing
	MessageID  string    `json:"message_id"`
	InReplyTo  []string  `json:"in_reply_to"`
	References []string  `json:"references"`
}

// HeaderOf parses the header block at the start of raw.
func HeaderOf(raw []byte) textproto.Header {
	h, _ := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	return h
}

// ParseEnvelope reads the fields of an envelope from a header.
func ParseEnvelope(th textproto.Header) Envelope {
	h := mail.Header{Header: gomessage.Header{Header: th}}
	env := Envelope{
		To:      addrList(h, "To"),
		Cc:      addrList(h, "Cc"),
		Bcc:     addrList(h, "Bcc"),
		ReplyTo: addrList(h, "Reply-To"),
	}
	if from := addrList(h, "From"); len(from) > 0 {
		env.From = &from[0]
	}
	env.Subject, _ = h.Subject()
	env.Subject = strings.TrimSpace(env.Subject)
	if t, err := h.Date(); err == nil && !t.IsZero() {
		env.Date = t.Unix()
	}
	env.MessageID, _ = h.MessageID()
	env.InReplyTo, _ = h.MsgIDList("In-Reply-To")
	env.References, _ = h.MsgIDList("References")
	if env.To == nil {
		env.To = []Address{}
	}
	if env.Cc == nil {
		env.Cc = []Address{}
	}
	if env.Bcc == nil {
		env.Bcc = []Address{}
	}
	if env.ReplyTo == nil {
		env.ReplyTo = []Address{}
	}
	if env.InReplyTo == nil {
		env.InReplyTo = []string{}
	}
	if env.References == nil {
		env.References = []string{}
	}
	return env
}

func addrList(h mail.Header, key string) []Address {
	if !h.Has(key) {
		return nil
	}
	list, err := h.AddressList(key)
	if err != nil || len(list) == 0 {
		// Malformed: show the raw text rather than nothing.
		raw, _ := h.Text(key)
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil
		}
		return []Address{{Name: raw}}
	}
	out := make([]Address, 0, len(list))
	for _, a := range list {
		out = append(out, Address{Name: strings.TrimSpace(a.Name), Address: strings.ToLower(a.Address)})
	}
	return out
}

// Attachment describes a non-body part.
type Attachment struct {
	Part        string `json:"part"` // IMAP-style part number, e.g. "2" or "1.2"
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	ContentID   string `json:"content_id,omitempty"`
	// Inline images are shown inside the HTML body; the client lists them
	// separately or not at all.
	Inline bool `json:"inline"`
}

// Message is a parsed message.
type Message struct {
	Envelope
	Text        string
	HTML        string
	Attachments []Attachment

	parts map[string][]byte // decoded bodies of attachments by part number
}

// maxPart caps the decoded size of one part kept in memory.
const maxPart = 64 << 20

// Parse reads a whole (or truncated) message. Errors in the MIME
// structure are tolerated: whatever could be read is returned.
func Parse(raw []byte) *Message {
	msg := &Message{parts: map[string][]byte{}}
	e, err := gomessage.Read(bytes.NewReader(raw))
	if e == nil {
		msg.Envelope = ParseEnvelope(HeaderOf(raw))
		if err != nil {
			msg.Text = string(raw)
		}
		return msg
	}
	msg.Envelope = ParseEnvelope(e.Header.Header)
	walk(e, "", 0, func(path string, e *gomessage.Entity) {
		ct, params := contentType(&e.Header)
		disp, dparams, _ := e.Header.ContentDisposition()
		disp = strings.ToLower(disp)
		body, _ := io.ReadAll(io.LimitReader(e.Body, maxPart))
		filename := strings.TrimSpace(dparams["filename"])
		if filename == "" {
			filename = strings.TrimSpace(params["name"])
		}
		isBody := disp != "attachment" && filename == ""
		switch {
		case isBody && ct == "text/plain":
			msg.Text = joinText(msg.Text, strings.ReplaceAll(validUTF8(body), "\r\n", "\n"))
		case isBody && ct == "text/html":
			msg.HTML = joinText(msg.HTML, validUTF8(body))
		default:
			msg.parts[path] = body
			msg.Attachments = append(msg.Attachments, Attachment{
				Part: path, Filename: filename, ContentType: ct, Size: len(body),
				ContentID: strings.Trim(strings.TrimSpace(e.Header.Get("Content-Id")), "<>"),
			})
		}
	})
	for i := range msg.Attachments {
		a := &msg.Attachments[i]
		if a.ContentID != "" && msg.HTML != "" && strings.HasPrefix(a.ContentType, "image/") &&
			strings.Contains(msg.HTML, "cid:"+a.ContentID) {
			a.Inline = true
		}
		if a.Filename == "" {
			a.Filename = defaultName(a.ContentType, i+1)
		}
	}
	if msg.Attachments == nil {
		msg.Attachments = []Attachment{}
	}
	return msg
}

func joinText(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n\n" + b
}

func validUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

func contentType(h *gomessage.Header) (string, map[string]string) {
	ct, params, err := h.ContentType()
	if err != nil {
		ct, _, _ = strings.Cut(ct, ";")
	}
	ct = strings.ToLower(strings.TrimSpace(ct))
	if ct == "" {
		ct = "text/plain"
	}
	if params == nil {
		params = map[string]string{}
	}
	return ct, params
}

func walk(e *gomessage.Entity, path string, depth int, visit func(string, *gomessage.Entity)) {
	if mr := e.MultipartReader(); mr != nil && depth < 20 {
		n := 0
		for {
			p, err := mr.NextPart()
			if p == nil || (err != nil && !gomessage.IsUnknownCharset(err) && !gomessage.IsUnknownEncoding(err)) {
				return
			}
			n++
			child := strconv.Itoa(n)
			if path != "" {
				child = path + "." + child
			}
			walk(p, child, depth+1, visit)
		}
	}
	if path == "" {
		path = "1"
	}
	visit(path, e)
}

func defaultName(ct string, n int) string {
	if ct == "message/rfc822" {
		return "邮件" + strconv.Itoa(n) + ".eml"
	}
	ext := ""
	if exts, _ := mime.ExtensionsByType(ct); len(exts) > 0 {
		ext = exts[0]
	}
	return "附件" + strconv.Itoa(n) + ext
}

// Part returns the decoded body of an attachment.
func (m *Message) Part(part string) (*Attachment, []byte, bool) {
	for i := range m.Attachments {
		if m.Attachments[i].Part == part {
			return &m.Attachments[i], m.parts[part], true
		}
	}
	return nil, nil, false
}

// HasAttachments reports whether there are attachments a user would see.
func (m *Message) HasAttachments() bool {
	for _, a := range m.Attachments {
		if !a.Inline {
			return true
		}
	}
	return false
}

// PlainText is the text body, or the HTML body turned into text.
func (m *Message) PlainText() string {
	if strings.TrimSpace(m.Text) != "" {
		return m.Text
	}
	if m.HTML != "" {
		return HTMLToText(m.HTML)
	}
	return ""
}

// Snippet is the first bit of the body on one line.
func (m *Message) Snippet(n int) string {
	var b strings.Builder
	count := 0
	space := false
	for _, line := range strings.Split(m.PlainText(), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, ">") {
			continue
		}
		for _, r := range t {
			if r == ' ' || r == '\t' || r == ' ' || r == '　' {
				space = true
				continue
			}
			if space && b.Len() > 0 {
				b.WriteByte(' ')
				count++
			}
			space = false
			b.WriteRune(r)
			count++
			if count >= n {
				return b.String() + "…"
			}
		}
		space = true
	}
	return b.String()
}

// dataURI encodes an inline part for use in HTML.
func dataURI(ct string, body []byte) string {
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
}

// Matches reports whether a lower-case search term appears in the sender,
// recipients or subject.
func (e *Envelope) Matches(q string) bool {
	if strings.Contains(strings.ToLower(e.Subject), q) {
		return true
	}
	check := func(list []Address) bool {
		for _, a := range list {
			if strings.Contains(strings.ToLower(a.Name), q) || strings.Contains(a.Address, q) {
				return true
			}
		}
		return false
	}
	if e.From != nil && check([]Address{*e.From}) {
		return true
	}
	return check(e.To) || check(e.Cc)
}
