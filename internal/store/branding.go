package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// BrandAssetRow is a branding image (table brand_assets): always a PNG that
// the server re-encoded. Kind is "logo" or "favicon".
type BrandAssetRow struct {
	Kind      string
	Data      []byte
	SHA256    string // hex
	Width     int
	Height    int
	UpdatedAt time.Time
	UpdatedBy int64 // 0: unknown or deleted user
}

// GetBrandAssets returns every stored branding image.
func (s *Store) GetBrandAssets(ctx context.Context) ([]BrandAssetRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT kind, data, sha256, width, height, updated_at, updated_by FROM brand_assets ORDER BY kind`)
	if err != nil {
		return nil, fmt.Errorf("get brand assets: %w", err)
	}
	defer rows.Close()
	var out []BrandAssetRow
	for rows.Next() {
		var (
			r       BrandAssetRow
			updated string
			by      sql.NullInt64
		)
		if err := rows.Scan(&r.Kind, &r.Data, &r.SHA256, &r.Width, &r.Height, &updated, &by); err != nil {
			return nil, fmt.Errorf("get brand assets: %w", err)
		}
		if r.UpdatedAt, err = parseTime(updated); err != nil {
			return nil, fmt.Errorf("get brand assets: %w", err)
		}
		r.UpdatedBy = by.Int64
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get brand assets: %w", err)
	}
	return out, nil
}

// PutBrandAsset inserts or replaces the image of r.Kind.
func (s *Store) PutBrandAsset(ctx context.Context, r BrandAssetRow) error {
	var by sql.NullInt64
	if r.UpdatedBy > 0 {
		by = sql.NullInt64{Int64: r.UpdatedBy, Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO brand_assets (kind, data, sha256, width, height, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind) DO UPDATE SET data = excluded.data, sha256 = excluded.sha256, width = excluded.width,
			height = excluded.height, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		r.Kind, r.Data, r.SHA256, r.Width, r.Height, formatTime(r.UpdatedAt), by)
	if err != nil {
		return fmt.Errorf("put brand asset: %w", err)
	}
	return nil
}

// DeleteBrandAsset removes the image of kind; deleting a missing one is not
// an error.
func (s *Store) DeleteBrandAsset(ctx context.Context, kind string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM brand_assets WHERE kind = ?`, kind); err != nil {
		return fmt.Errorf("delete brand asset: %w", err)
	}
	return nil
}
