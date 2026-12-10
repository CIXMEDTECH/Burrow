package db

import (
	"context"
	"fmt"
	"strings"
)

// CopyAll copies every row of every table from src to dst. dst must have an
// empty schema (Migrate already run). It is used to move an installation
// from SQLite to PostgreSQL.
func CopyAll(ctx context.Context, src, dst *DB) error {
	return dst.InTx(ctx, func(tx *Tx) error {
		for _, table := range Tables {
			var n int
			if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("target table %s is not empty", table)
			}
			if err := copyTable(ctx, src, tx, table); err != nil {
				return fmt.Errorf("copy %s: %w", table, err)
			}
			if dst.dialect == Postgres && table != "settings" && table != "web_sessions" {
				q := fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', 'id'), COALESCE((SELECT MAX(id) FROM %s), 0) + 1, false)", table, table)
				if _, err := tx.Exec(ctx, q); err != nil {
					return fmt.Errorf("reset sequence %s: %w", table, err)
				}
			}
		}
		return nil
	})
}

func copyTable(ctx context.Context, src *DB, dst *Tx, table string) error {
	rows, err := src.Query(ctx, "SELECT * FROM "+table)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")
	insert := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cols, ", "), placeholders)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		if _, err := dst.Exec(ctx, insert, vals...); err != nil {
			return err
		}
	}
	return rows.Err()
}
