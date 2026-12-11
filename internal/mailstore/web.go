package mailstore

import (
	"bufio"
	"context"
	"io"
	"os"
	"time"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/db"
)

// This file holds the operations the webmail uses. Changes go through a
// short-lived View so that IMAP sessions that have the folder selected see
// them at once, exactly as if another IMAP client had made them.

// StoredMessage is a message row.
type StoredMessage struct {
	ID    int64
	UID   imap.UID
	Blob  string
	Size  int64
	Date  time.Time
	Flags []imap.Flag
}

// Has reports whether the message has flag f.
func (s *StoredMessage) Has(f imap.Flag) bool { return flagSet(s.Flags).has(f) }

func scanStored(sc interface{ Scan(...any) error }) (*StoredMessage, error) {
	var sm StoredMessage
	var uid, date int64
	var flags string
	if err := sc.Scan(&sm.ID, &uid, &sm.Blob, &sm.Size, &date, &flags); err != nil {
		return nil, db.NotFound(err)
	}
	sm.UID = imap.UID(uid)
	sm.Date = time.Unix(date, 0)
	sm.Flags = parseFlags(flags).list()
	return &sm, nil
}

const storedCols = "id, uid, blob, size, internal_date, flags"

// ListMessages returns one page of a folder, newest first, and the number
// of messages in the folder.
func (m *Mailstore) ListMessages(ctx context.Context, f *FolderInfo, offset, limit int) (int, []*StoredMessage, error) {
	var total int
	if err := m.DB.QueryRow(ctx, "SELECT COUNT(*) FROM messages WHERE folder_id = ?", f.ID).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := m.DB.Query(ctx, "SELECT "+storedCols+" FROM messages WHERE folder_id = ? ORDER BY internal_date DESC, uid DESC LIMIT ? OFFSET ?",
		f.ID, limit, offset)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var out []*StoredMessage
	for rows.Next() {
		sm, err := scanStored(rows)
		if err != nil {
			return 0, nil, err
		}
		out = append(out, sm)
	}
	return total, out, rows.Err()
}

// SearchMessages returns up to limit messages, newest first, whose header
// (read from the blob) satisfies match.
func (m *Mailstore) SearchMessages(ctx context.Context, f *FolderInfo, limit int, match func(header []byte) bool) ([]*StoredMessage, error) {
	rows, err := m.DB.Query(ctx, "SELECT "+storedCols+" FROM messages WHERE folder_id = ? ORDER BY internal_date DESC, uid DESC", f.ID)
	if err != nil {
		return nil, err
	}
	var all []*StoredMessage
	for rows.Next() {
		sm, err := scanStored(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, sm)
	}
	rows.Close()
	var out []*StoredMessage
	for _, sm := range all {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := m.ReadHeader(sm.Blob)
		if err != nil {
			continue
		}
		if match(h) {
			out = append(out, sm)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// ReadHeader returns the raw header block of a blob (up to 256 KiB).
func (m *Mailstore) ReadHeader(blob string) ([]byte, error) {
	f, err := m.Blobs.Open(blob)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(io.LimitReader(f, 256<<10))
	var out []byte
	for {
		line, err := br.ReadBytes('\n')
		out = append(out, line...)
		if err != nil || len(line) == 1 || (len(line) == 2 && line[0] == '\r') {
			return out, nil
		}
	}
}

// ReadPrefix returns at most n bytes from the start of a blob.
func (m *Mailstore) ReadPrefix(blob string, n int64) ([]byte, error) {
	f, err := m.Blobs.Open(blob)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// OpenBlob opens a message file for reading.
func (m *Mailstore) OpenBlob(blob string) (*os.File, error) { return m.Blobs.Open(blob) }

// Message looks up one message by UID.
func (m *Mailstore) Message(ctx context.Context, f *FolderInfo, uid imap.UID) (*StoredMessage, error) {
	return scanStored(m.DB.QueryRow(ctx, "SELECT "+storedCols+" FROM messages WHERE folder_id = ? AND uid = ?", f.ID, int64(uid)))
}

func uidSetOf(uids []imap.UID) imap.UIDSet {
	var s imap.UIDSet
	for _, u := range uids {
		if u > 0 {
			s.AddNum(u)
		}
	}
	return s
}

// withView runs fn with a temporary read-write view of folder f.
func (m *Mailstore) withView(ctx context.Context, f *FolderInfo, fn func(v *View) error) error {
	v, _, err := m.Open(ctx, f, false)
	if err != nil {
		return err
	}
	defer v.Close()
	return fn(v)
}

// UpdateFlags adds and removes flags on the messages with the given UIDs.
func (m *Mailstore) UpdateFlags(ctx context.Context, f *FolderInfo, uids []imap.UID, add, remove []imap.Flag) error {
	set := uidSetOf(uids)
	if len(set) == 0 {
		return nil
	}
	return m.withView(ctx, f, func(v *View) error {
		v.fs.mu.Lock()
		defer v.fs.mu.Unlock()
		matches := v.matchLocked(set)
		var changes []match
		for i := range matches {
			nf := matches[i].msg.flags
			for _, fl := range add {
				nf = nf.add(fl)
			}
			for _, fl := range remove {
				nf = nf.remove(fl)
			}
			if !nf.equal(matches[i].msg.flags) {
				matches[i].msg.flags = nf
				changes = append(changes, matches[i])
			}
		}
		return v.setFlagsLocked(ctx, changes, nil)
	})
}

// MoveMessages moves messages to another folder of the same mailbox.
func (m *Mailstore) MoveMessages(ctx context.Context, f *FolderInfo, uids []imap.UID, dest *FolderInfo) error {
	set := uidSetOf(uids)
	if len(set) == 0 || f.ID == dest.ID {
		return nil
	}
	return m.withView(ctx, f, func(v *View) error {
		_, err := v.Move(ctx, set, dest)
		return err
	})
}

// RemoveMessages deletes messages for good.
func (m *Mailstore) RemoveMessages(ctx context.Context, f *FolderInfo, uids []imap.UID) error {
	set := uidSetOf(uids)
	if len(set) == 0 {
		return nil
	}
	return m.withView(ctx, f, func(v *View) error {
		return v.removeUIDs(set)
	})
}

// EmptyFolder deletes every message in a folder.
func (m *Mailstore) EmptyFolder(ctx context.Context, f *FolderInfo) error {
	return m.withView(ctx, f, func(v *View) error {
		return v.removeUIDs(imap.UIDSet{imap.UIDRange{Start: 1, Stop: 0}})
	})
}

func (v *View) removeUIDs(set imap.UIDSet) error {
	v.fs.mu.Lock()
	set = v.staticNumSet(set).(imap.UIDSet)
	var doomed []uint32
	for i, msg := range v.fs.msgs {
		if set.Contains(msg.uid) {
			doomed = append(doomed, uint32(i)+1)
		}
	}
	blobs, err := v.removeLocked(doomed)
	v.fs.mu.Unlock()
	for _, b := range blobs {
		v.m.Blobs.Remove(b)
	}
	return err
}
