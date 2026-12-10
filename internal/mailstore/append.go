package mailstore

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"burrow/internal/db"
)

// folderState is the shared in-memory index of a folder. It is loaded while
// at least one IMAP session has the folder selected. mu also serializes all
// writes to the folder so UIDs are assigned in order.
type folderState struct {
	id int64

	mu      sync.Mutex
	refs    int
	loaded  bool
	deleted bool
	msgs    []*msgMeta
	tracker *imapserver.MailboxTracker
}

type msgMeta struct {
	id    int64
	uid   imap.UID
	blob  string
	size  int64
	date  time.Time
	flags flagSet
}

// AppendOptions controls Append.
type AppendOptions struct {
	Flags     []imap.Flag
	Date      time.Time
	SkipQuota bool
}

// AppendResult reports the new message's UID.
type AppendResult struct {
	UIDValidity uint32
	UID         imap.UID
}

// AppendReader stores r as a new message in folder f.
func (m *Mailstore) AppendReader(ctx context.Context, f *FolderInfo, r io.Reader, opts AppendOptions) (*AppendResult, error) {
	blob, size, err := m.Blobs.Write(r, m.Store.MaxMessageBytes()+1<<20)
	if err != nil {
		return nil, err
	}
	res, err := m.AppendBlob(ctx, f, blob, size, opts)
	if err != nil {
		m.Blobs.Remove(blob)
		return nil, err
	}
	return res, nil
}

// AppendBlob adds an existing blob to folder f. On success the folder owns
// the blob; on failure the caller still owns it.
func (m *Mailstore) AppendBlob(ctx context.Context, f *FolderInfo, blob string, size int64, opts AppendOptions) (*AppendResult, error) {
	if !opts.SkipQuota {
		mb, err := m.Store.MailboxByID(ctx, f.MailboxID)
		if err != nil {
			return nil, err
		}
		if mb.QuotaBytes > 0 && mb.UsedBytes+size > mb.QuotaBytes {
			return nil, ErrQuotaExceeded
		}
	}
	if opts.Date.IsZero() {
		opts.Date = time.Now()
	}
	var flags flagSet
	for _, fl := range opts.Flags {
		flags = flags.add(fl)
	}

	fs := m.state(f.ID)
	fs.mu.Lock()
	if fs.deleted {
		fs.mu.Unlock()
		return nil, ErrNoFolder
	}
	var res AppendResult
	meta := &msgMeta{blob: blob, size: size, date: opts.Date, flags: flags}
	err := m.DB.InTx(ctx, func(tx *db.Tx) error {
		var uidNext, uidValidity int64
		if err := tx.QueryRow(ctx, "SELECT uid_next, uid_validity FROM folders WHERE id = ?", f.ID).Scan(&uidNext, &uidValidity); err != nil {
			return db.NotFound(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE folders SET uid_next = ? WHERE id = ?", uidNext+1, f.ID); err != nil {
			return err
		}
		id, err := tx.Insert(ctx, "INSERT INTO messages (folder_id, uid, blob, size, internal_date, flags) VALUES (?, ?, ?, ?, ?, ?)",
			f.ID, uidNext, blob, size, opts.Date.Unix(), flags.String())
		if err != nil {
			return err
		}
		meta.id = id
		meta.uid = imap.UID(uidNext)
		res = AppendResult{UIDValidity: uint32(uidValidity), UID: imap.UID(uidNext)}
		return m.Store.AddUsedBytes(ctx, tx, f.MailboxID, size)
	})
	if err != nil {
		fs.mu.Unlock()
		if err == db.ErrNotFound {
			return nil, ErrNoFolder
		}
		return nil, err
	}
	if fs.loaded {
		fs.msgs = append(fs.msgs, meta)
		fs.tracker.QueueNumMessages(uint32(len(fs.msgs)))
	}
	fs.mu.Unlock()

	if m.OnNewMessage != nil {
		m.OnNewMessage(f.MailboxID, f.Name)
	}
	return &res, nil
}

// load reads the folder index. fs.mu must be held.
func (m *Mailstore) load(ctx context.Context, fs *folderState) error {
	if fs.loaded {
		return nil
	}
	rows, err := m.DB.Query(ctx, "SELECT id, uid, blob, size, internal_date, flags FROM messages WHERE folder_id = ? ORDER BY uid", fs.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var msgs []*msgMeta
	for rows.Next() {
		var mm msgMeta
		var uid, date int64
		var flags string
		if err := rows.Scan(&mm.id, &uid, &mm.blob, &mm.size, &date, &flags); err != nil {
			return err
		}
		mm.uid = imap.UID(uid)
		mm.date = time.Unix(date, 0)
		mm.flags = parseFlags(flags)
		msgs = append(msgs, &mm)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	fs.msgs = msgs
	fs.tracker = imapserver.NewMailboxTracker(uint32(len(msgs)))
	fs.loaded = true
	return nil
}
