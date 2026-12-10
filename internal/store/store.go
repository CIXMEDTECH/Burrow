// Package store is the data access layer for everything except message
// storage (see package mailstore).
package store

import (
	"context"
	"sync"

	"burrow/internal/db"
)

// Store gives access to the database.
type Store struct {
	DB *db.DB

	settingsMu sync.RWMutex
	settings   map[string]string
	listeners  []func(key string)
}

// New creates a store and loads settings into memory.
func New(ctx context.Context, d *db.DB) (*Store, error) {
	s := &Store{DB: d}
	if err := s.loadSettings(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
