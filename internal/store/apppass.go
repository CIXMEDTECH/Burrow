package store

import (
	"context"

	"burrow/internal/db"
)

// AppPassword is a password for mail clients, needed when two-step
// verification is on (mail protocols cannot ask for a TOTP code).
type AppPassword struct {
	ID           int64  `json:"id"`
	MailboxID    int64  `json:"mailbox_id"`
	Name         string `json:"name"`
	PasswordHash string `json:"-"`
	CreatedAt    int64  `json:"created_at"`
	LastUsedAt   int64  `json:"last_used_at"`
}

// CreateAppPassword inserts an app password.
func (s *Store) CreateAppPassword(ctx context.Context, p *AppPassword) error {
	p.CreatedAt = db.Now()
	id, err := s.DB.Insert(ctx, "INSERT INTO app_passwords (mailbox_id, name, password_hash, created_at) VALUES (?, ?, ?, ?)",
		p.MailboxID, p.Name, p.PasswordHash, p.CreatedAt)
	p.ID = id
	return err
}

// ListAppPasswords lists a mailbox's app passwords.
func (s *Store) ListAppPasswords(ctx context.Context, mailboxID int64) ([]*AppPassword, error) {
	rows, err := s.DB.Query(ctx, "SELECT id, mailbox_id, name, password_hash, created_at, last_used_at FROM app_passwords WHERE mailbox_id = ? ORDER BY id", mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AppPassword
	for rows.Next() {
		var p AppPassword
		if err := rows.Scan(&p.ID, &p.MailboxID, &p.Name, &p.PasswordHash, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// TouchAppPassword records a successful use.
func (s *Store) TouchAppPassword(ctx context.Context, id int64) {
	s.DB.Exec(ctx, "UPDATE app_passwords SET last_used_at = ? WHERE id = ?", db.Now(), id)
}

// DeleteAppPassword removes an app password owned by mailboxID.
func (s *Store) DeleteAppPassword(ctx context.Context, mailboxID, id int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM app_passwords WHERE id = ? AND mailbox_id = ?", id, mailboxID)
	return err
}
