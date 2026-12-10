// Package config handles Burrow's bootstrap file.
//
// Almost all configuration lives in the database and is edited in the web UI.
// The bootstrap file only says which database to open, so that it can be
// changed from SQLite to PostgreSQL without touching docker-compose.yml.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const bootstrapName = "burrow.json"

// Bootstrap is the content of /data/burrow.json.
type Bootstrap struct {
	// DBDriver is "sqlite" (default) or "postgres".
	DBDriver string `json:"db_driver"`
	// DBDSN is the PostgreSQL connection string. Ignored for SQLite.
	DBDSN string `json:"db_dsn,omitempty"`
}

// Paths holds the well-known locations inside the data directory.
type Paths struct {
	Data   string // e.g. /data
	DB     string // SQLite database file
	Mail   string // message blobs
	Queue  string // outbound queue blobs
	Certs  string // ACME certificates and account keys
	Spool  string // temporary files
	Config string // bootstrap file
}

// NewPaths returns the standard layout under dataDir.
func NewPaths(dataDir string) Paths {
	return Paths{
		Data:   dataDir,
		DB:     filepath.Join(dataDir, "burrow.db"),
		Mail:   filepath.Join(dataDir, "mail"),
		Queue:  filepath.Join(dataDir, "queue"),
		Certs:  filepath.Join(dataDir, "certs"),
		Spool:  filepath.Join(dataDir, "tmp"),
		Config: filepath.Join(dataDir, bootstrapName),
	}
}

// Ensure creates every directory of the layout.
func (p Paths) Ensure() error {
	for _, dir := range []string{p.Data, p.Mail, p.Queue, p.Certs, p.Spool} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// LoadBootstrap reads the bootstrap file. A missing file means SQLite.
func LoadBootstrap(p Paths) (Bootstrap, error) {
	b := Bootstrap{DBDriver: "sqlite"}
	data, err := os.ReadFile(p.Config)
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	} else if err != nil {
		return b, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, err
	}
	if b.DBDriver == "" {
		b.DBDriver = "sqlite"
	}
	return b, nil
}

// SaveBootstrap writes the bootstrap file atomically.
func SaveBootstrap(p Paths, b Bootstrap) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.Config + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.Config)
}
