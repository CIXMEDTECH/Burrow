package mailstore

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/db"
	"burrow/internal/store"
)

// Delim is the IMAP hierarchy delimiter.
const Delim = '/'

// Errors returned by folder operations.
var (
	ErrNoFolder      = errors.New("no such folder")
	ErrFolderExists  = errors.New("folder already exists")
	ErrQuotaExceeded = errors.New("mailbox is full")
	ErrProtected     = errors.New("this folder cannot be changed")
)

// DefaultFolders are created for every new mailbox.
var DefaultFolders = []struct {
	Name, SpecialUse string
}{
	{"INBOX", ""},
	{"Drafts", string(imap.MailboxAttrDrafts)},
	{"Sent", string(imap.MailboxAttrSent)},
	{"Junk", string(imap.MailboxAttrJunk)},
	{"Trash", string(imap.MailboxAttrTrash)},
	{"Archive", string(imap.MailboxAttrArchive)},
}

// FolderInfo is a folder row.
type FolderInfo struct {
	ID          int64
	MailboxID   int64
	Name        string
	SpecialUse  string
	Subscribed  bool
	UIDValidity uint32
	UIDNext     imap.UID
}

// Mailstore stores folders and messages.
type Mailstore struct {
	DB    *db.DB
	Store *store.Store
	Blobs *Blobs

	mu     sync.Mutex
	states map[int64]*folderState

	// OnNewMessage is called after a message is added to a folder.
	OnNewMessage func(mailboxID int64, folder string)
}

// New creates a mailstore rooted at dir.
func New(st *store.Store, dir string) *Mailstore {
	return &Mailstore{DB: st.DB, Store: st, Blobs: &Blobs{Root: dir}, states: map[int64]*folderState{}}
}

func (m *Mailstore) state(folderID int64) *folderState {
	m.mu.Lock()
	defer m.mu.Unlock()
	fs := m.states[folderID]
	if fs == nil {
		fs = &folderState{id: folderID}
		m.states[folderID] = fs
	}
	return fs
}

// NormalizeName cleans a folder name; INBOX is case-insensitive.
func NormalizeName(name string) string {
	name = strings.Trim(name, string(Delim))
	if strings.EqualFold(name, "INBOX") {
		return "INBOX"
	}
	if len(name) > 6 && strings.EqualFold(name[:6], "INBOX/") {
		return "INBOX/" + name[6:]
	}
	return name
}

func newUIDValidity() uint32 { return uint32(time.Now().Unix()) }

// CreateDefaultFolders creates the standard folders for a new mailbox.
func (m *Mailstore) CreateDefaultFolders(ctx context.Context, q db.Querier, mailboxID int64) error {
	uv := newUIDValidity()
	for i, f := range DefaultFolders {
		_, err := q.Insert(ctx, `INSERT INTO folders (mailbox_id, name, special_use, subscribed, uid_validity, uid_next, created_at)
			VALUES (?, ?, ?, 1, ?, 1, ?)`, mailboxID, f.Name, f.SpecialUse, int64(uv)+int64(i), db.Now())
		if err != nil {
			return err
		}
	}
	return nil
}

const folderCols = "id, mailbox_id, name, special_use, subscribed, uid_validity, uid_next"

func scanFolder(sc interface{ Scan(...any) error }) (*FolderInfo, error) {
	var f FolderInfo
	var sub, uv, un int64
	if err := sc.Scan(&f.ID, &f.MailboxID, &f.Name, &f.SpecialUse, &sub, &uv, &un); err != nil {
		if errors.Is(db.NotFound(err), db.ErrNotFound) {
			return nil, ErrNoFolder
		}
		return nil, err
	}
	f.Subscribed = sub == 1
	f.UIDValidity = uint32(uv)
	f.UIDNext = imap.UID(un)
	return &f, nil
}

// Folder looks up a folder by name.
func (m *Mailstore) Folder(ctx context.Context, mailboxID int64, name string) (*FolderInfo, error) {
	return scanFolder(m.DB.QueryRow(ctx, "SELECT "+folderCols+" FROM folders WHERE mailbox_id = ? AND name = ?", mailboxID, NormalizeName(name)))
}

// FolderBySpecialUse finds the folder with a special-use attribute.
func (m *Mailstore) FolderBySpecialUse(ctx context.Context, mailboxID int64, use imap.MailboxAttr) (*FolderInfo, error) {
	return scanFolder(m.DB.QueryRow(ctx, "SELECT "+folderCols+" FROM folders WHERE mailbox_id = ? AND special_use = ? ORDER BY id LIMIT 1", mailboxID, string(use)))
}

// Folders lists a mailbox's folders.
func (m *Mailstore) Folders(ctx context.Context, mailboxID int64) ([]*FolderInfo, error) {
	rows, err := m.DB.Query(ctx, "SELECT "+folderCols+" FROM folders WHERE mailbox_id = ? ORDER BY name", mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*FolderInfo
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// CreateFolder creates a folder (and missing parents).
func (m *Mailstore) CreateFolder(ctx context.Context, mailboxID int64, name string, specialUse string) error {
	name = NormalizeName(name)
	if name == "" {
		return ErrNoFolder
	}
	if _, err := m.Folder(ctx, mailboxID, name); err == nil {
		return ErrFolderExists
	}
	parts := strings.Split(name, string(Delim))
	for i := 1; i <= len(parts); i++ {
		n := strings.Join(parts[:i], string(Delim))
		if _, err := m.Folder(ctx, mailboxID, n); err == nil {
			continue
		}
		su := ""
		if i == len(parts) {
			su = specialUse
		}
		_, err := m.DB.Insert(ctx, `INSERT INTO folders (mailbox_id, name, special_use, subscribed, uid_validity, uid_next, created_at)
			VALUES (?, ?, ?, 1, ?, 1, ?)`, mailboxID, n, su, int64(newUIDValidity()), db.Now())
		if err != nil {
			return err
		}
	}
	return nil
}

// DeleteFolder deletes a folder and its messages. INBOX cannot be deleted.
func (m *Mailstore) DeleteFolder(ctx context.Context, mailboxID int64, name string) error {
	f, err := m.Folder(ctx, mailboxID, name)
	if err != nil {
		return err
	}
	if f.Name == "INBOX" {
		return ErrProtected
	}
	fs := m.state(f.ID)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	blobs, size, err := m.folderBlobs(ctx, f.ID)
	if err != nil {
		return err
	}
	err = m.DB.InTx(ctx, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM messages WHERE folder_id = ?", f.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM folders WHERE id = ?", f.ID); err != nil {
			return err
		}
		return m.Store.AddUsedBytes(ctx, tx, mailboxID, -size)
	})
	if err != nil {
		return err
	}
	for _, b := range blobs {
		m.Blobs.Remove(b)
	}
	fs.deleted = true
	if fs.loaded {
		// Sessions that still have it selected see an empty mailbox.
		for i := len(fs.msgs); i > 0; i-- {
			fs.tracker.QueueExpunge(uint32(i))
		}
		fs.msgs = nil
	}
	return nil
}

func (m *Mailstore) folderBlobs(ctx context.Context, folderID int64) ([]string, int64, error) {
	rows, err := m.DB.Query(ctx, "SELECT blob, size FROM messages WHERE folder_id = ?", folderID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var blobs []string
	var total int64
	for rows.Next() {
		var b string
		var s int64
		if err := rows.Scan(&b, &s); err != nil {
			return nil, 0, err
		}
		blobs = append(blobs, b)
		total += s
	}
	return blobs, total, rows.Err()
}

// RenameFolder renames a folder and its children. INBOX cannot be renamed.
func (m *Mailstore) RenameFolder(ctx context.Context, mailboxID int64, oldName, newName string) error {
	oldName, newName = NormalizeName(oldName), NormalizeName(newName)
	if oldName == "INBOX" || newName == "INBOX" || newName == "" {
		return ErrProtected
	}
	if _, err := m.Folder(ctx, mailboxID, oldName); err != nil {
		return err
	}
	if _, err := m.Folder(ctx, mailboxID, newName); err == nil {
		return ErrFolderExists
	}
	all, err := m.Folders(ctx, mailboxID)
	if err != nil {
		return err
	}
	err = m.DB.InTx(ctx, func(tx *db.Tx) error {
		for _, f := range all {
			var n string
			switch {
			case f.Name == oldName:
				n = newName
			case strings.HasPrefix(f.Name, oldName+string(Delim)):
				n = newName + f.Name[len(oldName):]
			default:
				continue
			}
			if _, err := tx.Exec(ctx, "UPDATE folders SET name = ? WHERE id = ?", n, f.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// RFC 3501 6.3.5: create the superior names the new name needs.
	if i := strings.LastIndexByte(newName, Delim); i > 0 {
		if err := m.CreateFolder(ctx, mailboxID, newName[:i], ""); err != nil && err != ErrFolderExists {
			return err
		}
	}
	return nil
}

// SetSubscribed changes a folder's subscription.
func (m *Mailstore) SetSubscribed(ctx context.Context, mailboxID int64, name string, sub bool) error {
	f, err := m.Folder(ctx, mailboxID, name)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, "UPDATE folders SET subscribed = ? WHERE id = ?", db.Bool(sub), f.ID)
	return err
}

// FolderStatus is the data for STATUS.
type FolderStatus struct {
	Messages, Unseen, Deleted uint32
	Size                      int64
}

// Status counts messages in a folder.
func (m *Mailstore) Status(ctx context.Context, folderID int64) (*FolderStatus, error) {
	var st FolderStatus
	var total, size sqlNullInt
	err := m.DB.QueryRow(ctx, "SELECT COUNT(*), SUM(size) FROM messages WHERE folder_id = ?", folderID).Scan(&total, &size)
	if err != nil {
		return nil, err
	}
	st.Messages = uint32(total.v)
	st.Size = size.v
	rows, err := m.DB.Query(ctx, "SELECT flags FROM messages WHERE folder_id = ? AND flags <> ''", folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var seen uint32
	for rows.Next() {
		var f string
		rows.Scan(&f)
		fs := parseFlags(f)
		if fs.has(imap.FlagSeen) {
			seen++
		}
		if fs.has(imap.FlagDeleted) {
			st.Deleted++
		}
	}
	st.Unseen = st.Messages - seen
	return &st, rows.Err()
}

// sqlNullInt scans NULL as 0.
type sqlNullInt struct{ v int64 }

func (n *sqlNullInt) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		n.v = 0
	case int64:
		n.v = v
	case int32:
		n.v = int64(v)
	case float64:
		n.v = int64(v)
	case []byte:
		var x int64
		for _, c := range v {
			if c >= '0' && c <= '9' {
				x = x*10 + int64(c-'0')
			}
		}
		n.v = x
	case string:
		return n.Scan([]byte(v))
	}
	return nil
}

// DeleteMailboxData removes every blob of a mailbox. Call before deleting
// the mailbox row.
func (m *Mailstore) DeleteMailboxData(ctx context.Context, mailboxID int64) error {
	rows, err := m.DB.Query(ctx, "SELECT m.blob FROM messages m JOIN folders f ON f.id = m.folder_id WHERE f.mailbox_id = ?", mailboxID)
	if err != nil {
		return err
	}
	var blobs []string
	for rows.Next() {
		var b string
		rows.Scan(&b)
		blobs = append(blobs, b)
	}
	rows.Close()
	for _, b := range blobs {
		m.Blobs.Remove(b)
	}
	return nil
}
