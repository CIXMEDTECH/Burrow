package db

import (
	"context"
	"fmt"
	"strings"
)

// Tables lists every table in dependency order (parents first). It is used
// by Migrate and by CopyAll.
var Tables = []string{
	"settings", "domains", "mailboxes", "aliases", "app_passwords",
	"folders", "messages", "queue", "events", "web_sessions",
}

// schema is written in the subset of SQL shared by SQLite and PostgreSQL.
// {PK} is replaced per dialect. Integers are BIGINT everywhere, booleans are
// 0/1 and timestamps are Unix seconds.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS domains (
		id {PK},
		name TEXT NOT NULL UNIQUE,
		active BIGINT NOT NULL DEFAULT 1,
		dkim_selector TEXT NOT NULL,
		dkim_private TEXT NOT NULL,
		dkim_public TEXT NOT NULL,
		catchall TEXT NOT NULL DEFAULT '',
		created_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS mailboxes (
		id {PK},
		domain_id BIGINT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
		local_part TEXT NOT NULL,
		display_name TEXT NOT NULL DEFAULT '',
		password_hash TEXT NOT NULL,
		role TEXT NOT NULL DEFAULT 'user',
		quota_bytes BIGINT NOT NULL DEFAULT 0,
		used_bytes BIGINT NOT NULL DEFAULT 0,
		active BIGINT NOT NULL DEFAULT 1,
		totp_secret TEXT NOT NULL DEFAULT '',
		totp_enabled BIGINT NOT NULL DEFAULT 0,
		created_at BIGINT NOT NULL,
		UNIQUE (domain_id, local_part)
	)`,
	`CREATE TABLE IF NOT EXISTS aliases (
		id {PK},
		domain_id BIGINT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
		local_part TEXT NOT NULL,
		destinations TEXT NOT NULL,
		active BIGINT NOT NULL DEFAULT 1,
		created_at BIGINT NOT NULL,
		UNIQUE (domain_id, local_part)
	)`,
	`CREATE TABLE IF NOT EXISTS app_passwords (
		id {PK},
		mailbox_id BIGINT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		last_used_at BIGINT NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS folders (
		id {PK},
		mailbox_id BIGINT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		special_use TEXT NOT NULL DEFAULT '',
		subscribed BIGINT NOT NULL DEFAULT 1,
		uid_validity BIGINT NOT NULL,
		uid_next BIGINT NOT NULL DEFAULT 1,
		created_at BIGINT NOT NULL,
		UNIQUE (mailbox_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS messages (
		id {PK},
		folder_id BIGINT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
		uid BIGINT NOT NULL,
		blob TEXT NOT NULL,
		size BIGINT NOT NULL,
		internal_date BIGINT NOT NULL,
		flags TEXT NOT NULL DEFAULT '',
		UNIQUE (folder_id, uid)
	)`,
	`CREATE TABLE IF NOT EXISTS queue (
		id {PK},
		mail_from TEXT NOT NULL,
		rcpt_to TEXT NOT NULL,
		blob TEXT NOT NULL,
		size BIGINT NOT NULL,
		status TEXT NOT NULL,
		attempts BIGINT NOT NULL DEFAULT 0,
		next_attempt_at BIGINT NOT NULL,
		last_error TEXT NOT NULL DEFAULT '',
		sender_mailbox_id BIGINT NOT NULL DEFAULT 0,
		created_at BIGINT NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS queue_due ON queue (status, next_attempt_at)`,
	`CREATE TABLE IF NOT EXISTS events (
		id {PK},
		ts BIGINT NOT NULL,
		level TEXT NOT NULL,
		category TEXT NOT NULL,
		message TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS events_ts ON events (ts)`,
	`CREATE TABLE IF NOT EXISTS web_sessions (
		id TEXT PRIMARY KEY,
		mailbox_id BIGINT NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
		created_at BIGINT NOT NULL,
		expires_at BIGINT NOT NULL,
		ip TEXT NOT NULL DEFAULT '',
		user_agent TEXT NOT NULL DEFAULT ''
	)`,
}

// Migrate creates the schema if needed.
func (d *DB) Migrate(ctx context.Context) error {
	pk := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if d.dialect == Postgres {
		pk = "BIGSERIAL PRIMARY KEY"
	}
	for _, stmt := range schema {
		stmt = strings.ReplaceAll(stmt, "{PK}", pk)
		if _, err := d.sql.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w\n%s", err, stmt)
		}
	}
	return nil
}
