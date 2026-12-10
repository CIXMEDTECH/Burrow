package mailstore

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
)

func needsContent(o *imap.FetchOptions) bool {
	return o.Envelope || o.BodyStructure != nil || len(o.BodySection) > 0 || len(o.BinarySection) > 0 || len(o.BinarySectionSize) > 0
}

func (m *Mailstore) writeMessage(w *imapserver.FetchResponseWriter, msg *msgMeta, o *imap.FetchOptions) error {
	w.WriteUID(msg.uid)
	if o.Flags {
		w.WriteFlags(msg.flags.list())
	}
	if o.InternalDate {
		w.WriteInternalDate(msg.date)
	}
	if o.RFC822Size {
		w.WriteRFC822Size(msg.size)
	}
	if needsContent(o) {
		buf, err := m.Blobs.ReadAll(msg.blob)
		if err != nil {
			buf = nil // expunged concurrently: serve an empty message
		}
		if o.Envelope {
			w.WriteEnvelope(envelope(buf))
		}
		if o.BodyStructure != nil {
			w.WriteBodyStructure(imapserver.ExtractBodyStructure(bytes.NewReader(buf)))
		}
		for _, bs := range o.BodySection {
			b := imapserver.ExtractBodySection(bytes.NewReader(buf), bs)
			wc := w.WriteBodySection(bs, int64(len(b)))
			_, werr := wc.Write(b)
			cerr := wc.Close()
			if werr != nil {
				return werr
			}
			if cerr != nil {
				return cerr
			}
		}
		for _, bs := range o.BinarySection {
			b := imapserver.ExtractBinarySection(bytes.NewReader(buf), bs)
			wc := w.WriteBinarySection(bs, int64(len(b)))
			_, werr := wc.Write(b)
			cerr := wc.Close()
			if werr != nil {
				return werr
			}
			if cerr != nil {
				return cerr
			}
		}
		for _, bss := range o.BinarySectionSize {
			w.WriteBinarySectionSize(bss, imapserver.ExtractBinarySectionSize(bytes.NewReader(buf), bss))
		}
	}
	return w.Close()
}

func envelope(buf []byte) *imap.Envelope {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(buf)))
	if err != nil {
		return &imap.Envelope{}
	}
	return imapserver.ExtractEnvelope(h)
}

// Search runs SEARCH.
func (v *View) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	v.fs.mu.Lock()
	v.staticSearchCriteria(criteria)
	type cand struct {
		seq uint32
		msg msgMeta
	}
	cands := make([]cand, 0, len(v.fs.msgs))
	for i, msg := range v.fs.msgs {
		cands = append(cands, cand{seq: v.tracker.EncodeSeqNum(uint32(i) + 1), msg: *msg})
	}
	v.fs.mu.Unlock()

	var data imap.SearchData
	var seqSet imap.SeqSet
	var uidSet imap.UIDSet
	for _, c := range cands {
		ev := &evaluator{m: v.m, msg: &c.msg}
		if !ev.match(c.seq, criteria) {
			continue
		}
		uidSet.AddNum(c.msg.uid)
		var num uint32
		switch kind {
		case imapserver.NumKindSeq:
			if c.seq == 0 {
				continue
			}
			seqSet.AddNum(c.seq)
			num = c.seq
		case imapserver.NumKindUID:
			num = uint32(c.msg.uid)
		}
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		if data.Max == 0 || num > data.Max {
			data.Max = num
		}
		data.Count++
	}
	if kind == imapserver.NumKindSeq {
		data.All = seqSet
	} else {
		data.All = uidSet
	}
	if options.ReturnSave {
		v.searchRes = uidSet
	}
	return &data, nil
}

func (v *View) staticSearchCriteria(c *imap.SearchCriteria) {
	seqNums := make([]imap.SeqSet, 0, len(c.SeqNum))
	for _, s := range c.SeqNum {
		switch ns := v.staticNumSet(s).(type) {
		case imap.SeqSet:
			seqNums = append(seqNums, ns)
		case imap.UIDSet:
			c.UID = append(c.UID, ns)
		}
	}
	c.SeqNum = seqNums
	for i, u := range c.UID {
		c.UID[i] = v.staticNumSet(u).(imap.UIDSet)
	}
	for i := range c.Not {
		v.staticSearchCriteria(&c.Not[i])
	}
	for i := range c.Or {
		for j := range c.Or[i] {
			v.staticSearchCriteria(&c.Or[i][j])
		}
	}
}

// evaluator lazily loads message content while matching criteria.
type evaluator struct {
	m   *Mailstore
	msg *msgMeta
	buf []byte
	got bool
}

func (e *evaluator) content() []byte {
	if !e.got {
		e.buf, _ = e.m.Blobs.ReadAll(e.msg.blob)
		e.got = true
	}
	return e.buf
}

func (e *evaluator) entity() *gomessage.Entity {
	ent, _ := gomessage.Read(bytes.NewReader(e.content()))
	if ent == nil {
		ent, _ = gomessage.New(gomessage.Header{}, bytes.NewReader(nil))
	}
	return ent
}

func (e *evaluator) match(seq uint32, c *imap.SearchCriteria) bool {
	msg := e.msg
	for _, s := range c.SeqNum {
		if seq == 0 || !s.Contains(seq) {
			return false
		}
	}
	for _, u := range c.UID {
		if !u.Contains(msg.uid) {
			return false
		}
	}
	if !matchDate(msg.date, c.Since, c.Before) {
		return false
	}
	for _, f := range c.Flag {
		if !msg.flags.has(f) {
			return false
		}
	}
	for _, f := range c.NotFlag {
		if msg.flags.has(f) {
			return false
		}
	}
	if c.Larger != 0 && msg.size <= c.Larger {
		return false
	}
	if c.Smaller != 0 && msg.size >= c.Smaller {
		return false
	}
	if len(c.Header) > 0 || !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
		h := mail.Header{Header: e.entity().Header}
		for _, hc := range c.Header {
			if !matchHeaderFields(h.FieldsByKey(hc.Key), hc.Value) {
				return false
			}
		}
		if !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
			t, err := h.Date()
			if err != nil || !matchDate(t, c.SentSince, c.SentBefore) {
				return false
			}
		}
	}
	for _, t := range c.Text {
		if !matchEntity(e.entity(), t, true) {
			return false
		}
	}
	for _, b := range c.Body {
		if !matchEntity(e.entity(), b, false) {
			return false
		}
	}
	for i := range c.Not {
		if e.match(seq, &c.Not[i]) {
			return false
		}
	}
	for i := range c.Or {
		if !e.match(seq, &c.Or[i][0]) && !e.match(seq, &c.Or[i][1]) {
			return false
		}
	}
	return true
}

func matchDate(t, since, before time.Time) bool {
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if !since.IsZero() && t.Before(since) {
		return false
	}
	if !before.IsZero() && !t.Before(before) {
		return false
	}
	return true
}

func matchHeaderFields(fields gomessage.HeaderFields, pattern string) bool {
	if pattern == "" {
		return fields.Len() > 0
	}
	pattern = strings.ToLower(pattern)
	for fields.Next() {
		v, _ := fields.Text()
		if strings.Contains(strings.ToLower(v), pattern) {
			return true
		}
	}
	return false
}

func matchEntity(e *gomessage.Entity, pattern string, includeHeader bool) bool {
	if pattern == "" {
		return true
	}
	if includeHeader && matchHeaderFields(e.Header.Fields(), pattern) {
		return true
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				return false
			} else if err != nil {
				return false
			}
			if matchEntity(part, pattern, includeHeader) {
				return true
			}
		}
	}
	t, _, err := e.Header.ContentType()
	if err != nil {
		t = "text/plain"
	}
	if !strings.HasPrefix(t, "text/") && !strings.HasPrefix(t, "message/") {
		return false
	}
	buf, err := io.ReadAll(e.Body)
	if err != nil {
		return false
	}
	return bytes.Contains(bytes.ToLower(buf), bytes.ToLower([]byte(pattern)))
}
