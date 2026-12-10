package store

import (
	"context"

	"burrow/internal/db"
)

// Roles.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Mailbox is a user account with its own folders.
type Mailbox struct {
	ID           int64  `json:"id"`
	DomainID     int64  `json:"domain_id"`
	Domain       string `json:"domain"`
	LocalPart    string `json:"local_part"`
	DisplayName  string `json:"display_name"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	QuotaBytes   int64  `json:"quota_bytes"`
	UsedBytes    int64  `json:"used_bytes"`
	Active       bool   `json:"active"`
	TOTPSecret   string `json:"-"`
	TOTPEnabled  bool   `json:"totp_enabled"`
	CreatedAt    int64  `json:"created_at"`
}

// Address returns local@domain.
func (m *Mailbox) Address() string { return m.LocalPart + "@" + m.Domain }

// IsAdmin reports whether the mailbox has the admin role.
func (m *Mailbox) IsAdmin() bool { return m.Role == RoleAdmin }

const mailboxCols = `m.id, m.domain_id, d.name, m.local_part, m.display_name, m.password_hash, m.role,
	m.quota_bytes, m.used_bytes, m.active, m.totp_secret, m.totp_enabled, m.created_at`

const mailboxFrom = " FROM mailboxes m JOIN domains d ON d.id = m.domain_id "

func scanMailbox(sc interface{ Scan(...any) error }) (*Mailbox, error) {
	var m Mailbox
	var active, totp int64
	err := sc.Scan(&m.ID, &m.DomainID, &m.Domain, &m.LocalPart, &m.DisplayName, &m.PasswordHash, &m.Role,
		&m.QuotaBytes, &m.UsedBytes, &active, &m.TOTPSecret, &totp, &m.CreatedAt)
	if err != nil {
		return nil, db.NotFound(err)
	}
	m.Active = active == 1
	m.TOTPEnabled = totp == 1
	return &m, nil
}

// CreateMailbox inserts a mailbox. Folders are created by mailstore.
func (s *Store) CreateMailbox(ctx context.Context, q db.Querier, m *Mailbox) error {
	m.CreatedAt = db.Now()
	if m.Role == "" {
		m.Role = RoleUser
	}
	id, err := q.Insert(ctx, `INSERT INTO mailboxes (domain_id, local_part, display_name, password_hash, role, quota_bytes, active, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, m.DomainID, m.LocalPart, m.DisplayName, m.PasswordHash, m.Role, m.QuotaBytes, db.Bool(m.Active), m.CreatedAt)
	if err != nil {
		return err
	}
	m.ID = id
	return nil
}

// MailboxByAddress looks up a mailbox by normalized local part and domain.
func (s *Store) MailboxByAddress(ctx context.Context, local, domain string) (*Mailbox, error) {
	return scanMailbox(s.DB.QueryRow(ctx, "SELECT "+mailboxCols+mailboxFrom+"WHERE m.local_part = ? AND d.name = ?", local, domain))
}

// MailboxByID looks up a mailbox by id.
func (s *Store) MailboxByID(ctx context.Context, id int64) (*Mailbox, error) {
	return scanMailbox(s.DB.QueryRow(ctx, "SELECT "+mailboxCols+mailboxFrom+"WHERE m.id = ?", id))
}

// ListMailboxes lists mailboxes, optionally only for one domain.
func (s *Store) ListMailboxes(ctx context.Context, domainID int64) ([]*Mailbox, error) {
	q := "SELECT " + mailboxCols + mailboxFrom
	var args []any
	if domainID > 0 {
		q += "WHERE m.domain_id = ? "
		args = append(args, domainID)
	}
	q += "ORDER BY d.name, m.local_part"
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Mailbox
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateMailbox saves editable fields (not the password or TOTP).
func (s *Store) UpdateMailbox(ctx context.Context, m *Mailbox) error {
	_, err := s.DB.Exec(ctx, "UPDATE mailboxes SET display_name = ?, role = ?, quota_bytes = ?, active = ? WHERE id = ?",
		m.DisplayName, m.Role, m.QuotaBytes, db.Bool(m.Active), m.ID)
	return err
}

// SetPassword replaces a mailbox password hash.
func (s *Store) SetPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.DB.Exec(ctx, "UPDATE mailboxes SET password_hash = ? WHERE id = ?", hash, id)
	return err
}

// SetTOTP stores the TOTP secret and enabled flag.
func (s *Store) SetTOTP(ctx context.Context, id int64, secret string, enabled bool) error {
	_, err := s.DB.Exec(ctx, "UPDATE mailboxes SET totp_secret = ?, totp_enabled = ? WHERE id = ?", secret, db.Bool(enabled), id)
	return err
}

// AddUsedBytes adjusts the quota usage counter.
func (s *Store) AddUsedBytes(ctx context.Context, q db.Querier, id, delta int64) error {
	_, err := q.Exec(ctx, "UPDATE mailboxes SET used_bytes = used_bytes + ? WHERE id = ?", delta, id)
	return err
}

// DeleteMailbox deletes a mailbox row (folders and messages cascade).
func (s *Store) DeleteMailbox(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM mailboxes WHERE id = ?", id)
	return err
}

// CountAdmins returns the number of active admin mailboxes.
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM mailboxes WHERE role = ? AND active = 1", RoleAdmin).Scan(&n)
	return n, err
}
