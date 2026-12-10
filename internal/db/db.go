// Package db wraps database/sql so the same queries run on SQLite and
// PostgreSQL. Queries are written with "?" placeholders and rewritten to
// "$1, $2, ..." for PostgreSQL.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Dialect identifies the SQL flavour.
type Dialect int

const (
	SQLite Dialect = iota
	Postgres
)

func (d Dialect) String() string {
	if d == Postgres {
		return "postgres"
	}
	return "sqlite"
}

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Querier is implemented by *DB and *Tx.
type Querier interface {
	Exec(ctx context.Context, query string, args ...any) (sql.Result, error)
	Query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
	Insert(ctx context.Context, query string, args ...any) (int64, error)
	Dialect() Dialect
}

// DB is a database handle.
type DB struct {
	sql     *sql.DB
	dialect Dialect
}

// OpenSQLite opens (and creates) an SQLite database file.
func OpenSQLite(path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	s, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer at a time. A single connection avoids
	// SQLITE_BUSY errors entirely; queries here are short.
	s.SetMaxOpenConns(1)
	d := &DB{sql: s, dialect: SQLite}
	if err := s.Ping(); err != nil {
		s.Close()
		return nil, err
	}
	return d, nil
}

// OpenPostgres opens a PostgreSQL database.
func OpenPostgres(dsn string) (*DB, error) {
	s, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	s.SetMaxOpenConns(20)
	s.SetConnMaxIdleTime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.PingContext(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return &DB{sql: s, dialect: Postgres}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.sql.Close() }

// Dialect returns the SQL flavour.
func (d *DB) Dialect() Dialect { return d.dialect }

func (d *DB) rebind(q string) string { return rebind(d.dialect, q) }

func rebind(dialect Dialect, q string) string {
	if dialect != Postgres || !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	n := 0
	inQuote := false
	for _, r := range q {
		switch {
		case r == '\'':
			inQuote = !inQuote
			b.WriteRune(r)
		case r == '?' && !inQuote:
			n++
			fmt.Fprintf(&b, "$%d", n)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (d *DB) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return d.sql.ExecContext(ctx, d.rebind(q), args...)
}

func (d *DB) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.sql.QueryContext(ctx, d.rebind(q), args...)
}

func (d *DB) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return d.sql.QueryRowContext(ctx, d.rebind(q), args...)
}

// Insert runs an INSERT and returns the new row id. The query must not
// contain a RETURNING clause.
func (d *DB) Insert(ctx context.Context, q string, args ...any) (int64, error) {
	var id int64
	err := d.sql.QueryRowContext(ctx, d.rebind(q+" RETURNING id"), args...).Scan(&id)
	return id, err
}

// Tx is a transaction.
type Tx struct {
	tx      *sql.Tx
	dialect Dialect
}

// Begin starts a transaction.
func (d *DB) Begin(ctx context.Context) (*Tx, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, dialect: d.dialect}, nil
}

// InTx runs fn in a transaction and commits it if fn returns nil.
func (d *DB) InTx(ctx context.Context, fn func(tx *Tx) error) error {
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (t *Tx) Dialect() Dialect { return t.dialect }
func (t *Tx) Commit() error    { return t.tx.Commit() }
func (t *Tx) Rollback() error  { return t.tx.Rollback() }

func (t *Tx) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, rebind(t.dialect, q), args...)
}

func (t *Tx) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, rebind(t.dialect, q), args...)
}

func (t *Tx) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, rebind(t.dialect, q), args...)
}

func (t *Tx) Insert(ctx context.Context, q string, args ...any) (int64, error) {
	var id int64
	err := t.tx.QueryRowContext(ctx, rebind(t.dialect, q+" RETURNING id"), args...).Scan(&id)
	return id, err
}

// NotFound converts sql.ErrNoRows to ErrNotFound.
func NotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Bool converts a bool to the integer stored in the database.
func Bool(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// Now returns the current Unix time in seconds.
func Now() int64 { return time.Now().Unix() }
