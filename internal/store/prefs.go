package store

import (
	"context"
	"errors"

	"burrow/internal/db"
)

// Compose formats.
const (
	FormatMarkdown = "markdown" // sent as HTML with the Markdown source as the plain-text part
	FormatPlain    = "plain"    // sent as plain text only
)

// MailPrefs are a mailbox's own settings for writing mail.
type MailPrefs struct {
	Signature string `json:"signature"`
	Format    string `json:"format"`
}

// MailPrefs returns the mailbox's settings, or the defaults.
func (s *Store) MailPrefs(ctx context.Context, mailboxID int64) (*MailPrefs, error) {
	p := MailPrefs{Format: FormatMarkdown}
	err := s.DB.QueryRow(ctx, "SELECT signature, compose_format FROM mail_prefs WHERE mailbox_id = ?", mailboxID).Scan(&p.Signature, &p.Format)
	if err != nil && !errors.Is(db.NotFound(err), db.ErrNotFound) {
		return nil, err
	}
	if p.Format != FormatPlain {
		p.Format = FormatMarkdown
	}
	return &p, nil
}

// SetMailPrefs saves the mailbox's settings.
func (s *Store) SetMailPrefs(ctx context.Context, mailboxID int64, p *MailPrefs) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO mail_prefs (mailbox_id, signature, compose_format, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (mailbox_id) DO UPDATE SET signature = excluded.signature, compose_format = excluded.compose_format, updated_at = excluded.updated_at`,
		mailboxID, p.Signature, p.Format, db.Now())
	return err
}
