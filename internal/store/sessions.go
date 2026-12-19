package store

import (
	"context"

	"burrow/internal/db"
)

// WebSession is a signed-in browser session. ID is the SHA-256 of the
// cookie value, so a database leak does not leak live sessions.
type WebSession struct {
	ID        string
	MailboxID int64
	CreatedAt int64
	ExpiresAt int64
	IP        string
	UserAgent string
	// ActorID is set when an admin opened this mailbox from the admin
	// console: the session belongs to the mailbox, the actor is the admin.
	ActorID int64
}

// CreateWebSession stores a session.
func (s *Store) CreateWebSession(ctx context.Context, ws *WebSession) error {
	_, err := s.DB.Exec(ctx, "INSERT INTO web_sessions (id, mailbox_id, created_at, expires_at, ip, user_agent, actor_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		ws.ID, ws.MailboxID, ws.CreatedAt, ws.ExpiresAt, ws.IP, ws.UserAgent, ws.ActorID)
	return err
}

// WebSessionByID returns an unexpired session.
func (s *Store) WebSessionByID(ctx context.Context, id string) (*WebSession, error) {
	var ws WebSession
	err := s.DB.QueryRow(ctx, "SELECT id, mailbox_id, created_at, expires_at, ip, user_agent, actor_id FROM web_sessions WHERE id = ? AND expires_at > ?", id, db.Now()).
		Scan(&ws.ID, &ws.MailboxID, &ws.CreatedAt, &ws.ExpiresAt, &ws.IP, &ws.UserAgent, &ws.ActorID)
	if err != nil {
		return nil, db.NotFound(err)
	}
	return &ws, nil
}

// ExtendWebSession moves the expiry forward.
func (s *Store) ExtendWebSession(ctx context.Context, id string, expires int64) {
	s.DB.Exec(ctx, "UPDATE web_sessions SET expires_at = ? WHERE id = ?", expires, id)
}

// DeleteWebSession signs a session out.
func (s *Store) DeleteWebSession(ctx context.Context, id string) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM web_sessions WHERE id = ?", id)
	return err
}

// DeleteWebSessionsFor signs out every session of a mailbox, and every
// session an admin opened into it.
func (s *Store) DeleteWebSessionsFor(ctx context.Context, mailboxID int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM web_sessions WHERE mailbox_id = ?", mailboxID)
	return err
}

// DeleteActorSessions ends every session an admin opened into other
// mailboxes, e.g. when the admin loses the admin role.
func (s *Store) DeleteActorSessions(ctx context.Context, actorID int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM web_sessions WHERE actor_id = ?", actorID)
	return err
}

// auditKeep is how long the admin access record is kept.
const auditKeep = 365 * 24 * 60 * 60

// PurgeExpired removes expired sessions, old events and admin access
// records older than a year.
func (s *Store) PurgeExpired(ctx context.Context, eventsBefore int64) {
	s.DB.Exec(ctx, "DELETE FROM web_sessions WHERE expires_at <= ?", db.Now())
	s.DB.Exec(ctx, "DELETE FROM events WHERE ts < ?", eventsBefore)
	s.DB.Exec(ctx, "DELETE FROM audit_log WHERE ts < ?", db.Now()-auditKeep)
}
