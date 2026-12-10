package store

import (
	"context"
	"strings"

	"burrow/internal/db"
)

// Alias forwards an address to one or more destinations. Destinations can
// be local mailboxes, other aliases or external addresses.
type Alias struct {
	ID           int64    `json:"id"`
	DomainID     int64    `json:"domain_id"`
	Domain       string   `json:"domain"`
	LocalPart    string   `json:"local_part"`
	Destinations []string `json:"destinations"`
	Active       bool     `json:"active"`
	CreatedAt    int64    `json:"created_at"`
}

// Address returns local@domain.
func (a *Alias) Address() string { return a.LocalPart + "@" + a.Domain }

const aliasCols = "a.id, a.domain_id, d.name, a.local_part, a.destinations, a.active, a.created_at"
const aliasFrom = " FROM aliases a JOIN domains d ON d.id = a.domain_id "

func scanAlias(sc interface{ Scan(...any) error }) (*Alias, error) {
	var a Alias
	var dests string
	var active int64
	if err := sc.Scan(&a.ID, &a.DomainID, &a.Domain, &a.LocalPart, &dests, &active, &a.CreatedAt); err != nil {
		return nil, db.NotFound(err)
	}
	a.Active = active == 1
	a.Destinations = SplitList(dests)
	return &a, nil
}

// SplitList splits a comma or whitespace separated list.
func SplitList(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' })
	out := f[:0]
	for _, v := range f {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// CreateAlias inserts an alias.
func (s *Store) CreateAlias(ctx context.Context, q db.Querier, a *Alias) error {
	a.CreatedAt = db.Now()
	id, err := q.Insert(ctx, "INSERT INTO aliases (domain_id, local_part, destinations, active, created_at) VALUES (?, ?, ?, ?, ?)",
		a.DomainID, a.LocalPart, strings.Join(a.Destinations, ","), db.Bool(a.Active), a.CreatedAt)
	if err != nil {
		return err
	}
	a.ID = id
	return nil
}

// AliasByAddress looks up an alias.
func (s *Store) AliasByAddress(ctx context.Context, local, domain string) (*Alias, error) {
	return scanAlias(s.DB.QueryRow(ctx, "SELECT "+aliasCols+aliasFrom+"WHERE a.local_part = ? AND d.name = ?", local, domain))
}

// AliasByID looks up an alias.
func (s *Store) AliasByID(ctx context.Context, id int64) (*Alias, error) {
	return scanAlias(s.DB.QueryRow(ctx, "SELECT "+aliasCols+aliasFrom+"WHERE a.id = ?", id))
}

// ListAliases lists aliases, optionally for one domain.
func (s *Store) ListAliases(ctx context.Context, domainID int64) ([]*Alias, error) {
	q := "SELECT " + aliasCols + aliasFrom
	var args []any
	if domainID > 0 {
		q += "WHERE a.domain_id = ? "
		args = append(args, domainID)
	}
	q += "ORDER BY d.name, a.local_part"
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Alias
	for rows.Next() {
		a, err := scanAlias(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AliasesTargeting returns active aliases that list addr as a destination.
func (s *Store) AliasesTargeting(ctx context.Context, addr string) ([]*Alias, error) {
	all, err := s.ListAliases(ctx, 0)
	if err != nil {
		return nil, err
	}
	var out []*Alias
	for _, a := range all {
		if !a.Active {
			continue
		}
		for _, d := range a.Destinations {
			if strings.EqualFold(d, addr) {
				out = append(out, a)
				break
			}
		}
	}
	return out, nil
}

// UpdateAlias saves destinations and active state.
func (s *Store) UpdateAlias(ctx context.Context, a *Alias) error {
	_, err := s.DB.Exec(ctx, "UPDATE aliases SET destinations = ?, active = ? WHERE id = ?", strings.Join(a.Destinations, ","), db.Bool(a.Active), a.ID)
	return err
}

// DeleteAlias removes an alias.
func (s *Store) DeleteAlias(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, "DELETE FROM aliases WHERE id = ?", id)
	return err
}
