package db

import (
	"context"
	"fmt"
	"strings"
)

// Tables lists every table in dependency order (parents first). It is used
// by Migrate and by CopyAll.
var Tables = []string{
	"settings", "domains", "mailboxes", "aliases", "app_passwords", "mail_prefs",
	"folders", "messages", "queue", "events", "web_sessions", "audit_log",
}

// NoSerialID lists the tables whose primary key is not a serial id.
var NoSerialID = map[string]bool{"settings": true, "web_sessions": true, "mail_prefs": true}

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
	`CREATE TABLE IF NOT EXISTS mail_prefs (
		mailbox_id BIGINT PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
		signature TEXT NOT NULL DEFAULT '',
		compose_format TEXT NOT NULL DEFAULT 'markdown',
		updated_at BIGINT NOT NULL DEFAULT 0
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
		user_agent TEXT NOT NULL DEFAULT '',
		actor_id BIGINT NOT NULL DEFAULT 0
	)`,
	// What admins did inside other people's mailboxes. Addresses are
	// copied so that the record survives deleting either mailbox.
	`CREATE TABLE IF NOT EXISTS audit_log (
		id {PK},
		ts BIGINT NOT NULL,
		actor_id BIGINT NOT NULL,
		actor TEXT NOT NULL,
		target_id BIGINT NOT NULL,
		target TEXT NOT NULL,
		visit TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS audit_log_target ON audit_log (target_id, id)`,
	`CREATE INDEX IF NOT EXISTS audit_log_ts ON audit_log (ts)`,
}

// addedColumns are columns added to tables after their first release.
// CREATE TABLE IF NOT EXISTS leaves existing tables alone, so Migrate adds
// them where they are missing.
var addedColumns = []struct{ table, column, def string }{
	{"web_sessions", "actor_id", "BIGINT NOT NULL DEFAULT 0"},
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
	for _, c := range addedColumns {
		ok, err := d.hasColumn(ctx, c.table, c.column)
		if err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		if ok {
			continue
		}
		if _, err := d.sql.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.column, c.def)); err != nil {
			return fmt.Errorf("migrate: add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

func (d *DB) hasColumn(ctx context.Context, table, column string) (bool, error) {
	q := "SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?"
	if d.dialect == Postgres {
		q = "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?"
	}
	var n int
	err := d.QueryRow(ctx, q, table, column).Scan(&n)
	return n > 0, err
}
