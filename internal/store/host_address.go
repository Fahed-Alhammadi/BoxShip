package store

import (
	"context"
	"fmt"
)

// HostAddresses returns the address set for each host that has one
// (host id → IP or domain name).
func (s *Store) HostAddresses(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, address FROM hosts WHERE address <> ''`)
	if err != nil {
		return nil, fmt.Errorf("host addresses: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, addr string
		if err := rows.Scan(&id, &addr); err != nil {
			return nil, fmt.Errorf("host addresses: %w", err)
		}
		out[id] = addr
	}
	return out, rows.Err()
}

// SetHostAddress stores a host's address ("" clears it). ErrNotFound for
// an unknown id.
func (s *Store) SetHostAddress(ctx context.Context, id, address string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE hosts SET address = ? WHERE id = ?`, address, id)
	if err != nil {
		return fmt.Errorf("set host address: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}
