package store

import (
	"context"

	"burrow/internal/db"
)

// Domain is a mail domain hosted by Burrow.
type Domain struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Active       bool   `json:"active"`
	DKIMSelector string `json:"dkim_selector"`
	DKIMPrivate  string `json:"-"`
	DKIMPublic   string `json:"dkim_public"`
	CatchAll     string `json:"catchall"`
	CreatedAt    int64  `json:"created_at"`

	// Filled by list queries.
	Mailboxes int `json:"mailboxes"`
	Aliases   int `json:"aliases"`
}

const domainCols = "id, name, active, dkim_selector, dkim_private, dkim_public, catchall, created_at"

func scanDomain(sc interface{ Scan(...any) error }) (*Domain, error) {
	var d Domain
	var active int64
	err := sc.Scan(&d.ID, &d.Name, &active, &d.DKIMSelector, &d.DKIMPrivate, &d.DKIMPublic, &d.CatchAll, &d.CreatedAt)
	if err != nil {
		return nil, db.NotFound(err)
	}
	d.Active = active == 1
	return &d, nil
}

// CreateDomain inserts a domain.
func (s *Store) CreateDomain(ctx context.Context, d *Domain) error {
	d.CreatedAt = db.Now()
	id, err := s.DB.Insert(ctx, `INSERT INTO domains (name, active, dkim_selector, dkim_private, dkim_public, catchall, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, d.Name, db.Bool(d.Active), d.DKIMSelector, d.DKIMPrivate, d.DKIMPublic, d.CatchAll, d.CreatedAt)
	if err != nil {
		return err
	}
	d.ID = id
	return nil
}

// DomainByName returns a domain by its (normalized) name.
func (s *Store) DomainByName(ctx context.Context, name string) (*Domain, error) {
	return scanDomain(s.DB.QueryRow(ctx, "SELECT "+domainCols+" FROM domains WHERE name = ?", name))
}

// DomainByID returns a domain by id.
func (s *Store) DomainByID(ctx context.Context, id int64) (*Domain, error) {
	return scanDomain(s.DB.QueryRow(ctx, "SELECT "+domainCols+" FROM domains WHERE id = ?", id))
}

// ListDomains returns all domains with mailbox and alias counts.
func (s *Store) ListDomains(ctx context.Context) ([]*Domain, error) {
	rows, err := s.DB.Query(ctx, "SELECT "+domainCols+" FROM domains ORDER BY name")
	if err != nil {
		return nil, err
	}
	var out []*Domain
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, d := range out {
		s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM mailboxes WHERE domain_id = ?", d.ID).Scan(&d.Mailboxes)
		s.DB.QueryRow(ctx, "SELECT COUNT(*) FROM aliases WHERE domain_id = ?", d.ID).Scan(&d.Aliases)
	}
	return out, nil
}

// UpdateDomain saves active and catch-all.
func (s *Store) UpdateDomain(ctx context.Context, d *Domain) error {
	_, err := s.DB.Exec(ctx, "UPDATE domains SET active = ?, catchall = ? WHERE id = ?", db.Bool(d.Active), d.CatchAll, d.ID)
	return err
}

// UpdateDomainDKIM replaces the DKIM key.
func (s *Store) UpdateDomainDKIM(ctx context.Context, id int64, selector, private, public string) error {
	_, err := s.DB.Exec(ctx, "UPDATE domains SET dkim_selector = ?, dkim_private = ?, dkim_public = ? WHERE id = ?", selector, private, public, id)
	return err
}

// DeleteDomain removes a domain and (by cascade) its mailboxes and aliases.
// Callers must delete message blobs first.
func (s *Store) DeleteDomain(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM domains WHERE id = ?", id)
	return err
}
