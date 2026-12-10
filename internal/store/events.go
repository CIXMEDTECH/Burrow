package store

import (
	"context"

	"burrow/internal/db"
)

// Event is a log entry shown in the admin console.
type Event struct {
	ID       int64  `json:"id"`
	TS       int64  `json:"ts"`
	Level    string `json:"level"`    // info, warn, error
	Category string `json:"category"` // smtp, imap, queue, auth, tls, setup, system
	Message  string `json:"message"`
	Detail   string `json:"detail"`
}

// AddEvent stores an event.
func (s *Store) AddEvent(ctx context.Context, e *Event) error {
	if e.TS == 0 {
		e.TS = db.Now()
	}
	_, err := s.DB.Exec(ctx, "INSERT INTO events (ts, level, category, message, detail) VALUES (?, ?, ?, ?, ?)",
		e.TS, e.Level, e.Category, e.Message, e.Detail)
	return err
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	Category string
	Level    string
	Search   string
	BeforeID int64
	Limit    int
}

// ListEvents returns events, newest first.
func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]*Event, error) {
	q := "SELECT id, ts, level, category, message, detail FROM events WHERE 1=1"
	var args []any
	if f.Category != "" {
		q += " AND category = ?"
		args = append(args, f.Category)
	}
	if f.Level != "" {
		q += " AND level = ?"
		args = append(args, f.Level)
	}
	if f.Search != "" {
		q += " AND (message LIKE ? OR detail LIKE ?)"
		args = append(args, "%"+f.Search+"%", "%"+f.Search+"%")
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
	var out []*Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TS, &e.Level, &e.Category, &e.Message, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, &e)
	}
	return out, rows.Err()
}

// CountEventsSince counts events of a level since ts.
func (s *Store) CountEventsSince(ctx context.Context, level string, ts int64) int {
	var n int
	s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM events WHERE level = ? AND ts >= ?", level, ts).Scan(&n)
	return n
}
