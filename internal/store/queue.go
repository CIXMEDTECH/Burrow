package store

import (
	"context"

	"burrow/internal/db"
)

// Queue statuses.
const (
	QueueQueued  = "queued"
	QueueSending = "sending"
	QueueFailed  = "failed" // permanent failure, bounce sent
	QueueSent    = "sent"
)

// QueueItem is one outbound recipient of one message.
type QueueItem struct {
	ID              int64  `json:"id"`
	MailFrom        string `json:"mail_from"`
	RcptTo          string `json:"rcpt_to"`
	Blob            string `json:"-"`
	Size            int64  `json:"size"`
	Status          string `json:"status"`
	Attempts        int    `json:"attempts"`
	NextAttemptAt   int64  `json:"next_attempt_at"`
	LastError       string `json:"last_error"`
	SenderMailboxID int64  `json:"sender_mailbox_id"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

const queueCols = "id, mail_from, rcpt_to, blob, size, status, attempts, next_attempt_at, last_error, sender_mailbox_id, created_at, updated_at"

func scanQueue(sc interface{ Scan(...any) error }) (*QueueItem, error) {
	var q QueueItem
	err := sc.Scan(&q.ID, &q.MailFrom, &q.RcptTo, &q.Blob, &q.Size, &q.Status, &q.Attempts, &q.NextAttemptAt, &q.LastError, &q.SenderMailboxID, &q.CreatedAt, &q.UpdatedAt)
	return &q, db.NotFound(err)
}

// Enqueue inserts queue items (one per recipient) sharing a blob.
func (s *Store) Enqueue(ctx context.Context, items []*QueueItem) error {
	return s.DB.InTx(ctx, func(tx *db.Tx) error {
		now := db.Now()
		for _, it := range items {
			it.Status = QueueQueued
			it.CreatedAt, it.UpdatedAt = now, now
			if it.NextAttemptAt == 0 {
				it.NextAttemptAt = now
			}
			id, err := tx.Insert(ctx, `INSERT INTO queue (mail_from, rcpt_to, blob, size, status, attempts, next_attempt_at, last_error, sender_mailbox_id, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, 0, ?, '', ?, ?, ?)`, it.MailFrom, it.RcptTo, it.Blob, it.Size, it.Status, it.NextAttemptAt, it.SenderMailboxID, now, now)
			if err != nil {
				return err
			}
			it.ID = id
		}
		return nil
	})
}

// ClaimDue marks up to limit due items as sending and returns them.
func (s *Store) ClaimDue(ctx context.Context, limit int) ([]*QueueItem, error) {
	var out []*QueueItem
	err := s.DB.InTx(ctx, func(tx *db.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+queueCols+" FROM queue WHERE status = ? AND next_attempt_at <= ? ORDER BY next_attempt_at LIMIT ?", QueueQueued, db.Now(), limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			it, err := scanQueue(rows)
			if err != nil {
				rows.Close()
				return err
			}
			out = append(out, it)
		}
		rows.Close()
		for _, it := range out {
			if _, err := tx.Exec(ctx, "UPDATE queue SET status = ?, updated_at = ? WHERE id = ?", QueueSending, db.Now(), it.ID); err != nil {
				return err
			}
			it.Status = QueueSending
		}
		return nil
	})
	return out, err
}

// UpdateQueueItem saves the result of a delivery attempt.
func (s *Store) UpdateQueueItem(ctx context.Context, it *QueueItem) error {
	it.UpdatedAt = db.Now()
	_, err := s.DB.Exec(ctx, "UPDATE queue SET status = ?, attempts = ?, next_attempt_at = ?, last_error = ?, updated_at = ? WHERE id = ?",
		it.Status, it.Attempts, it.NextAttemptAt, it.LastError, it.UpdatedAt, it.ID)
	return err
}

// ResetSending puts items left in "sending" (after a crash) back in the queue.
func (s *Store) ResetSending(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, "UPDATE queue SET status = ? WHERE status = ?", QueueQueued, QueueSending)
	return err
}

// QueueItemByID returns a queue item.
func (s *Store) QueueItemByID(ctx context.Context, id int64) (*QueueItem, error) {
	return scanQueue(s.DB.QueryRow(ctx, "SELECT "+queueCols+" FROM queue WHERE id = ?", id))
}

// ListQueue lists queue items by status ("" = all active).
func (s *Store) ListQueue(ctx context.Context, status string, limit int) ([]*QueueItem, error) {
	q := "SELECT " + queueCols + " FROM queue"
	var args []any
	switch status {
	case "":
		q += " WHERE status IN (?, ?)"
		args = append(args, QueueQueued, QueueSending)
	case "all":
	default:
		q += " WHERE status = ?"
		args = append(args, status)
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*QueueItem
	for rows.Next() {
		it, err := scanQueue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// QueueCounts returns the number of items per status.
func (s *Store) QueueCounts(ctx context.Context) map[string]int {
	out := map[string]int{QueueQueued: 0, QueueSending: 0, QueueFailed: 0, QueueSent: 0}
	rows, err := s.DB.Query(ctx, "SELECT status, COUNT(*) FROM queue GROUP BY status")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		rows.Scan(&st, &n)
		out[st] = n
	}
	return out
}

// DeleteQueueItem removes an item and reports whether its blob is now
// unreferenced.
func (s *Store) DeleteQueueItem(ctx context.Context, id int64) (blob string, orphan bool, err error) {
	it, err := s.QueueItemByID(ctx, id)
	if err != nil {
		return "", false, err
	}
	if _, err := s.DB.Exec(ctx, "DELETE FROM queue WHERE id = ?", id); err != nil {
		return "", false, err
	}
	return it.Blob, !s.BlobInUse(ctx, it.Blob), nil
}

// BlobInUse reports whether any unfinished queue item references blob.
func (s *Store) BlobInUse(ctx context.Context, blob string) bool {
	var n int
	s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM queue WHERE blob = ? AND status IN (?, ?)", blob, QueueQueued, QueueSending).Scan(&n)
	return n > 0
}

// PurgeFinishedQueue deletes finished items older than ts and returns blobs
// that are no longer referenced.
func (s *Store) PurgeFinishedQueue(ctx context.Context, ts int64) []string {
	rows, err := s.DB.Query(ctx, "SELECT DISTINCT blob FROM queue WHERE status IN (?, ?) AND updated_at < ?", QueueSent, QueueFailed, ts)
	if err != nil {
		return nil
	}
	var blobs []string
	for rows.Next() {
		var b string
		rows.Scan(&b)
		blobs = append(blobs, b)
	}
	rows.Close()
	s.DB.Exec(ctx, "DELETE FROM queue WHERE status IN (?, ?) AND updated_at < ?", QueueSent, QueueFailed, ts)
	var orphans []string
	for _, b := range blobs {
		var n int
		s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM queue WHERE blob = ?", b).Scan(&n)
		if n == 0 {
			orphans = append(orphans, b)
		}
	}
	return orphans
}

// RetryQueueItem schedules an item for immediate retry.
func (s *Store) RetryQueueItem(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, "UPDATE queue SET status = ?, next_attempt_at = ?, updated_at = ? WHERE id = ? AND status IN (?, ?)",
		QueueQueued, db.Now(), db.Now(), id, QueueQueued, QueueFailed)
	return err
}
