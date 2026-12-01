package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SealRow inserts a row whose secret column is sealed with an AAD that
// includes the row's own id: insert runs first (with an empty or NULL
// secret) and returns the new id, seal(id) seals the value, and update
// stores it. All three run in one transaction, so a failure anywhere
// leaves no row behind. Stacks (.env) and registries (password) use it.
//
// insert should map a unique violation to ErrConflict (isUniqueViolation);
// SealRow returns errors from the callbacks unchanged.
func (s *Store) SealRow(
	ctx context.Context,
	insert func(tx *sql.Tx) (int64, error),
	seal func(id int64) ([]byte, error),
	update func(tx *sql.Tx, id int64, sealed []byte) error,
) (int64, error) {
	if insert == nil || seal == nil || update == nil {
		return 0, errors.New("seal row: nil callback")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("seal row: %w", err)
	}
	defer tx.Rollback()
	id, err := insert(tx)
	if err != nil {
		return 0, err
	}
	sealed, err := seal(id)
	if err != nil {
		return 0, err
	}
	if err := update(tx, id, sealed); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("seal row: %w", err)
	}
	return id, nil
}
