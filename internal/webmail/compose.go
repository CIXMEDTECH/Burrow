package webmail

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	"burrow/internal/util"
)

// File is an attachment of a message being written.
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// Draft is a message being written in the web client.
type Draft struct {
	From        Address
	To, Cc, Bcc []Address
	Subject     string
	Text        string
	// HTML, when set, is sent next to Text as multipart/alternative.
	HTML       string
	InReplyTo  []string
	References []string
	Files      []File
	Date       time.Time
	MessageID  string // without angle brackets; generated if empty
	// ComposeFormat is remembered in drafts (X-Burrow-Compose) so that
	// the editor reopens them the way they were written.
	ComposeFormat string
}

// ComposeHeader names the header that keeps a draft's compose format.
const ComposeHeader = "X-Burrow-Compose"

// ParseAddresses parses what the user typed into a recipient field:
// addresses separated by commas, semicolons, spaces or new lines, with or
// without display names.
func ParseAddresses(fields []string) ([]Address, error) {
	var out []Address
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		// People type full-width or semicolon separators; mail.ParseAddressList
		// only knows commas.
		f = strings.NewReplacer("，", ",", "；", ",", ";", ",", "\n", ",", "\r", "", "\t", " ").Replace(f)
		list, err := mail.ParseAddressList(f)
		if err != nil {
			list = nil
			for _, p := range strings.Split(f, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				if a, err := mail.ParseAddress(p); err == nil {
					list = append(list, a)
					continue
				}
				// "a@x.com b@y.com": bare addresses separated by spaces.
				for _, w := range strings.Fields(p) {
					a, err := mail.ParseAddress(w)
					if err != nil {
						return nil, fmt.Errorf("地址 %q 格式不对", p)
					}
					list = append(list, a)
				}
			}
		}
		for _, a := range list {
			n, err := util.NormalizeAddress(a.Address)
			if err != nil {
				return nil, fmt.Errorf("地址 %q 格式不对", a.Address)
			}
			if seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, Address{Name: strings.TrimSpace(a.Name), Address: n})
		}
	}
	return out, nil
}

func mailAddrs(list []Address) []*mail.Address {
	out := make([]*mail.Address, 0, len(list))
	for _, a := range list {
		out = append(out, &mail.Address{Name: a.Name, Address: a.Address})
	}
	return out
}

// Build writes the message as RFC 5322 text. The Bcc header is left out;
// use BccHeader for copies kept in Sent or Drafts.
func (d *Draft) Build() ([]byte, error) {
	if d.From.Address == "" {
		return nil, errors.New("缺少发件人")
	}
	var h mail.Header
	if d.Date.IsZero() {
		d.Date = time.Now()
	}
	h.SetDate(d.Date)
	h.SetAddressList("From", mailAddrs([]Address{d.From}))
	if len(d.To) > 0 {
		h.SetAddressList("To", mailAddrs(d.To))
	}
	if len(d.Cc) > 0 {
		h.SetAddressList("Cc", mailAddrs(d.Cc))
	}
	if len(d.To) == 0 && len(d.Cc) == 0 {
		// RFC 5322 needs a destination field; this is what other
		// clients write for Bcc-only mail.
		h.Set("To", "undisclosed-recipients:;")
	}
	h.SetSubject(d.Subject)
	if d.MessageID == "" {
		d.MessageID = util.RandomToken(16) + "@" + util.DomainOf(d.From.Address)
	}
	h.SetMessageID(d.MessageID)
	if len(d.InReplyTo) > 0 {
		h.SetMsgIDList("In-Reply-To", d.InReplyTo)
	}
	if len(d.References) > 0 {
		h.SetMsgIDList("References", d.References)
	}
	if d.ComposeFormat != "" {
		h.Set(ComposeHeader, d.ComposeFormat)
	}

	text := strings.ReplaceAll(d.Text, "\r\n", "\n")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	var buf bytes.Buffer
	if d.HTML != "" && len(d.Files) == 0 {
		iw, err := mail.CreateInlineWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		if err := d.writeAlternatives(iw, text); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	if len(d.Files) == 0 {
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		h.Set("Content-Transfer-Encoding", transferEncoding(text))
		w, err := gomessage.CreateWriter(&buf, h.Header)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, text); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	mw, err := mail.CreateWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	if d.HTML != "" {
		iw, err := mw.CreateInline()
		if err != nil {
			return nil, err
		}
		if err := d.writeAlternatives(iw, text); err != nil {
			return nil, err
		}
	} else {
		var th mail.InlineHeader
		th.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		th.Set("Content-Transfer-Encoding", transferEncoding(text))
		tw, err := mw.CreateSingleInline(th)
		if err != nil {
			return nil, err
		}
		io.WriteString(tw, text)
		if err := tw.Close(); err != nil {
			return nil, err
		}
	}
	for _, f := range d.Files {
		var ah mail.AttachmentHeader
		ct := f.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		ah.SetContentType(ct, map[string]string{"name": f.Name})
		ah.SetFilename(f.Name)
		ah.Set("Content-Transfer-Encoding", "base64")
		aw, err := mw.CreateAttachment(ah)
		if err != nil {
			return nil, err
		}
		if _, err := aw.Write(f.Data); err != nil {
			return nil, err
		}
		if err := aw.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeAlternatives writes the text and HTML versions, plain text first
// as RFC 2046 asks (clients show the last one they understand).
func (d *Draft) writeAlternatives(iw *mail.InlineWriter, text string) error {
	for _, p := range []struct{ ctype, body string }{{"text/plain", text}, {"text/html", d.HTML}} {
		var ph mail.InlineHeader
		ph.SetContentType(p.ctype, map[string]string{"charset": "utf-8"})
		ph.Set("Content-Transfer-Encoding", transferEncoding(p.body))
		pw, err := iw.CreatePart(ph)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(pw, p.body); err != nil {
			return err
		}
		if err := pw.Close(); err != nil {
			return err
		}
	}
	return iw.Close()
}

// transferEncoding keeps plain ASCII text readable in the raw message and
// uses quoted-printable otherwise (safe for any server on the way).
func transferEncoding(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if len(line) > 900 {
			return "quoted-printable"
		}
		for i := 0; i < len(line); i++ {
			if line[i] >= 0x80 || (line[i] < 0x20 && line[i] != '\t' && line[i] != '\r') {
				return "quoted-printable"
			}
		}
	}
	return "7bit"
}

// BccHeader returns a "Bcc:" header line (with CRLF) for the copy kept in
// Sent or Drafts, or "" if there are no Bcc recipients.
func BccHeader(bcc []Address) string {
	if len(bcc) == 0 {
		return ""
	}
	var h mail.Header
	h.SetAddressList("Bcc", mailAddrs(bcc))
	var buf bytes.Buffer
	textproto.WriteHeader(&buf, h.Header.Header)
	return strings.TrimSuffix(buf.String(), "\r\n")
}

// ContentTypeFor guesses a type from a file name.
func ContentTypeFor(name, given string) string {
	given = strings.TrimSpace(given)
	if given != "" && given != "application/octet-stream" {
		if t, _, err := mime.ParseMediaType(given); err == nil {
			return t
		}
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		if t := mime.TypeByExtension(strings.ToLower(name[i:])); t != "" {
			t, _, _ = strings.Cut(t, ";")
			return t
		}
	}
	return "application/octet-stream"
}
