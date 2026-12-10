package smtpd

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
)

// readMessage reads at most max bytes and normalizes line endings to CRLF.
func readMessage(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		io.Copy(io.Discard, r)
		return nil, errTooLarge
	}
	return normalizeCRLF(data), nil
}

func normalizeCRLF(b []byte) []byte {
	if !bytes.Contains(b, []byte("\n")) {
		return b
	}
	out := make([]byte, 0, len(b)+len(b)/40)
	var prev byte
	for _, c := range b {
		if c == '\n' && prev != '\r' {
			out = append(out, '\r')
		}
		out = append(out, c)
		prev = c
	}
	return out
}

// parseHeader reads the header block of msg.
func parseHeader(msg []byte) (mail.Header, error) {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(msg)))
	if err != nil {
		return mail.Header{}, err
	}
	return mail.Header{Header: message.Header{Header: h}}, nil
}

// countReceived counts Received: header fields, for loop detection.
func countReceived(h mail.Header) int {
	n := 0
	f := h.FieldsByKey("Received")
	for f.Next() {
		n++
	}
	return n
}

// foldHeader formats "Name: value" folded at roughly 78 columns, CRLF ended.
func foldHeader(name, value string) string {
	line := name + ": "
	var b strings.Builder
	col := len(line)
	b.WriteString(line)
	for i, word := range strings.Fields(value) {
		if i > 0 {
			if col+1+len(word) > 76 {
				b.WriteString("\r\n\t")
				col = 1
			} else {
				b.WriteByte(' ')
				col++
			}
		}
		b.WriteString(word)
		col += len(word)
	}
	b.WriteString("\r\n")
	return b.String()
}

func receivedHeader(from, by, with, id, rcpt string) string {
	v := ""
	if from != "" {
		v += "from " + from + " "
	}
	v += fmt.Sprintf("by %s (Burrow) with %s id %s", by, with, id)
	if rcpt != "" {
		v += " for <" + rcpt + ">"
	}
	v += "; " + time.Now().Format(time.RFC1123Z)
	return foldHeader("Received", v)
}
