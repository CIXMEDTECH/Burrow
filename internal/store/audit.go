package store

import (
	"context"

	"burrow/internal/db"
)

// Audit actions.
const (
	AuditEnter  = "enter"  // admin opened the mailbox
	AuditLeave  = "leave"  // admin went back to the admin console
	AuditRead   = "read"   // opened a message
	AuditSend   = "send"   // sent a message as the mailbox
	AuditDraft  = "draft"  // saved a draft
	AuditMove   = "move"   // moved messages
	AuditDelete = "delete" // deleted messages or emptied a folder
	AuditFolder = "folder" // created, renamed or deleted a folder
	AuditRaw    = "raw"    // downloaded a message or an attachment
)

// AuditEntry is one thing an admin did inside someone else's mailbox.
type AuditEntry struct {
	ID       int64  `json:"id"`
	TS       int64  `json:"ts"`
	ActorID  int64  `json:"actor_id"`
	Actor    string `json:"actor"`
	TargetID int64  `json:"target_id"`
	Target   string `json:"target"`
	Visit    string `json:"visit"`
	Action   string `json:"action"`
	Detail   string `json:"detail"`
	IP       string `json:"ip"`
}

// AddAudit stores an entry.
func (s *Store) AddAudit(ctx context.Context, e *AuditEntry) error {
	if e.TS == 0 {
		e.TS = db.Now()
	}
	id, err := s.DB.Insert(ctx, `INSERT INTO audit_log (ts, actor_id, actor, target_id, target, visit, action, detail, ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.TS, e.ActorID, e.Actor, e.TargetID, e.Target, e.Visit, e.Action, e.Detail, e.IP)
	if err == nil {
		e.ID = id
	}
	return err
}

// AuditFilter narrows ListAudit.
type AuditFilter struct {
	TargetID int64
	Action   string
	BeforeID int64
	Limit    int
}

// ListAudit returns entries, newest first.
func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]*AuditEntry, error) {
	q := "SELECT id, ts, actor_id, actor, target_id, target, visit, action, detail, ip FROM audit_log WHERE 1=1"
	var args []any
	if f.TargetID > 0 {
		q += " AND target_id = ?"
		args = append(args, f.TargetID)
	}
	if f.Action != "" {
		q += " AND action = ?"
		args = append(args, f.Action)
	}
	if f.BeforeID > 0 {
		q += " AND id < ?"
		args = append(args, f.BeforeID)
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit)
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.ActorID, &e.Actor, &e.TargetID, &e.Target, &e.Visit, &e.Action, &e.Detail, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, &e)
	}
	return out, rows.Err()
}
