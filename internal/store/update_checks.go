package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Image update check results (Milestone 6, migration 0005): one row per
// (host, image reference, image ID), and the digests users chose to ignore.

// Check statuses as stored (the CHECK of update_checks).
const (
	CheckCurrent      = "current"
	CheckAvailable    = "available"
	CheckPulled       = "pulled"
	CheckNotCheckable = "not-checkable"
	CheckError        = "error"
	CheckIgnored      = "ignored"
)

// MaxIgnoresPerHost caps the ignored digests of one host (a user with host
// access cannot grow the table without bound).
const MaxIgnoresPerHost = 1000

// MaxCheckRowsPerHost caps the check results of one host (twice the
// containers the checker looks at per host); a write beyond it evicts the
// oldest checks.
const MaxCheckRowsPerHost = 2000

// ErrTooManyIgnores is returned by Ignore when a host has MaxIgnoresPerHost.
var ErrTooManyIgnores = errors.New("too many ignored image versions on this host")

// UpdateCheckRow is one row of update_checks.
type UpdateCheckRow struct {
	HostID       string
	ImageRef     string
	ImageID      string
	Status       string
	Reason       string
	LocalDigest  string
	RemoteDigest string
	Source       string
	CheckedAt    time.Time
	LastOKAt     *time.Time
}

// okStatus reports whether a row with this status is a successful check
// (the registry answered).
func okStatus(s string) bool {
	return s == CheckCurrent || s == CheckAvailable || s == CheckPulled || s == CheckIgnored
}

// PutChecks stores the results of one check run of a host in one
// transaction. complete (the run covered every container of the host)
// deletes the host's rows that are not in rows (containers gone). An error
// row keeps the previous remote digest and the time of the last good
// result (LastOKAt), so "last known" stays visible; a good row sets
// LastOKAt to its CheckedAt.
func (s *Store) PutChecks(ctx context.Context, hostID string, rows []UpdateCheckRow, complete bool) error {
	var seen [][2]string
	if complete {
		seen = make([][2]string, 0, len(rows))
		for _, r := range rows {
			seen = append(seen, [2]string{r.ImageRef, r.ImageID})
		}
	}
	return s.putChecks(ctx, hostID, rows, seen, complete, "", time.Time{})
}

// PutCheckRun stores the results of a check run of a host that saw the
// (image reference, image ID) pairs in seen (every pair its containers
// use, also those the run did not finish): rows of other pairs are deleted
// (containers gone), the unfinished pairs keep their last result. A run
// that stopped early therefore cannot leave rows behind, whatever an
// engine lists from run to run. A row checked after the run started is kept
// too: a check of one image wrote it for a container the run cannot have
// seen (updated meanwhile). A zero started keeps none.
func (s *Store) PutCheckRun(ctx context.Context, hostID string, rows []UpdateCheckRow, seen [][2]string, started time.Time) error {
	if seen == nil {
		seen = [][2]string{}
	}
	return s.putChecks(ctx, hostID, rows, seen, true, "", started)
}

// PutRefChecks stores the results of a check of one image reference on a
// host, replacing every row of that reference (image IDs no container uses
// any more are deleted).
func (s *Store) PutRefChecks(ctx context.Context, hostID, ref string, rows []UpdateCheckRow) error {
	for _, r := range rows {
		if r.ImageRef != ref {
			return fmt.Errorf("put checks: row for %q in a check of %q", r.ImageRef, ref)
		}
	}
	seen := make([][2]string, 0, len(rows))
	for _, r := range rows {
		seen = append(seen, [2]string{r.ImageRef, r.ImageID})
	}
	return s.putChecks(ctx, hostID, rows, seen, true, ref, time.Time{})
}

// putChecks upserts rows; with prune, the host's rows (of onlyRef, when
// set) whose pair is not in seen are deleted, except those checked after
// started (when set). Every write then keeps at most MaxCheckRowsPerHost
// rows per host, evicting the oldest checks. Nothing is stored for a host
// that was removed meanwhile.
func (s *Store) putChecks(ctx context.Context, hostID string, rows []UpdateCheckRow, seen [][2]string, prune bool, onlyRef string, started time.Time) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// Error rows and the prune read first: take the write lock before
		// (see withWriteTx).
		if err := lockHostRow(ctx, tx, hostID); err != nil {
			return err
		}
		return putChecksTx(ctx, tx, hostID, rows, seen, prune, onlyRef, started)
	})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func putChecksTx(ctx context.Context, tx *sql.Tx, hostID string, rows []UpdateCheckRow, seen [][2]string, prune bool, onlyRef string, started time.Time) error {
	keep := make(map[[2]string]bool, len(seen))
	for _, k := range seen {
		keep[k] = true
	}
	for _, r := range rows {
		if r.Status == CheckError {
			var prevStatus, prevRemote string
			var prevChecked int64
			var prevOK sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT status, remote_digest, checked_at, last_ok_at FROM update_checks
				WHERE host_id = ? AND image_ref = ? AND image_id = ?`, hostID, r.ImageRef, r.ImageID).
				Scan(&prevStatus, &prevRemote, &prevChecked, &prevOK)
			switch {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return fmt.Errorf("put checks: %w", err)
			default:
				if r.RemoteDigest == "" {
					r.RemoteDigest = prevRemote
				}
				switch {
				case okStatus(prevStatus):
					t := time.Unix(prevChecked, 0).UTC()
					r.LastOKAt = &t
				case prevOK.Valid:
					t := time.Unix(prevOK.Int64, 0).UTC()
					r.LastOKAt = &t
				}
			}
		} else if okStatus(r.Status) {
			t := r.CheckedAt
			r.LastOKAt = &t
		} else {
			r.LastOKAt = nil
		}
		var lastOK any
		if r.LastOKAt != nil {
			lastOK = r.LastOKAt.Unix()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO update_checks
			(host_id, image_ref, image_id, status, reason, local_digest, remote_digest, source, checked_at, last_ok_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id, image_ref, image_id) DO UPDATE SET status = excluded.status, reason = excluded.reason,
				local_digest = excluded.local_digest, remote_digest = excluded.remote_digest, source = excluded.source,
				checked_at = excluded.checked_at, last_ok_at = excluded.last_ok_at`,
			hostID, r.ImageRef, r.ImageID, r.Status, r.Reason, r.LocalDigest, r.RemoteDigest, r.Source,
			r.CheckedAt.Unix(), lastOK); err != nil {
			return fmt.Errorf("put checks: %w", err)
		}
	}
	if prune {
		q := `SELECT image_ref, image_id FROM update_checks WHERE host_id = ?`
		args := []any{hostID}
		if onlyRef != "" {
			q += ` AND image_ref = ?`
			args = append(args, onlyRef)
		}
		if !started.IsZero() {
			q += ` AND checked_at <= ?`
			args = append(args, started.Unix())
		}
		existing, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("put checks: %w", err)
		}
		var stale [][2]string
		for existing.Next() {
			var k [2]string
			if err := existing.Scan(&k[0], &k[1]); err != nil {
				existing.Close()
				return err
			}
			if !keep[k] {
				stale = append(stale, k)
			}
		}
		existing.Close()
		if err := existing.Err(); err != nil {
			return err
		}
		for _, k := range stale {
			if _, err := tx.ExecContext(ctx, `DELETE FROM update_checks WHERE host_id = ? AND image_ref = ? AND image_id = ?`,
				hostID, k[0], k[1]); err != nil {
				return fmt.Errorf("put checks: %w", err)
			}
		}
	}
	// Hard cap per host: the oldest checks go first.
	if _, err := tx.ExecContext(ctx, `DELETE FROM update_checks WHERE host_id = ? AND (image_ref, image_id) IN (
		SELECT image_ref, image_id FROM update_checks WHERE host_id = ?
		ORDER BY checked_at DESC, image_ref, image_id LIMIT -1 OFFSET ?)`, hostID, hostID, MaxCheckRowsPerHost); err != nil {
		return fmt.Errorf("put checks: cap: %w", err)
	}
	return nil
}

// Checks returns a host's check results, by image reference and image ID.
func (s *Store) Checks(ctx context.Context, hostID string) ([]UpdateCheckRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, image_ref, image_id, status, reason, local_digest, remote_digest,
		source, checked_at, last_ok_at FROM update_checks WHERE host_id = ? ORDER BY image_ref, image_id`, hostID)
	if err != nil {
		return nil, fmt.Errorf("checks: %w", err)
	}
	defer rows.Close()
	var out []UpdateCheckRow
	for rows.Next() {
		var r UpdateCheckRow
		var checked int64
		var lastOK sql.NullInt64
		if err := rows.Scan(&r.HostID, &r.ImageRef, &r.ImageID, &r.Status, &r.Reason, &r.LocalDigest, &r.RemoteDigest,
			&r.Source, &checked, &lastOK); err != nil {
			return nil, fmt.Errorf("checks: %w", err)
		}
		r.CheckedAt = time.Unix(checked, 0).UTC()
		if lastOK.Valid {
			t := time.Unix(lastOK.Int64, 0).UTC()
			r.LastOKAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Ignore hides "update available" for digest of ref (the normalised
// reference, "docker.io/library/nginx:1.27") on a host; by is the user (0 =
// unknown; one deleted meanwhile is stored as unknown). Ignoring twice is not an error.
func (s *Store) Ignore(ctx context.Context, hostID, ref, digest string, by int64) error {
	// One statement, so SQLite takes the write lock first and a concurrent
	// writer makes it wait (busy_timeout). A transaction that read first
	// would be refused at once when another writer committed in between.
	res, err := s.db.ExecContext(ctx, `INSERT INTO update_ignores (host_id, image_ref, digest, created_by, created_at)
		SELECT ?, ?, ?, (SELECT id FROM users WHERE id = ?), ?
		WHERE NOT EXISTS (SELECT 1 FROM update_ignores WHERE host_id = ? AND image_ref = ? AND digest = ?)
		  AND (SELECT COUNT(*) FROM update_ignores WHERE host_id = ?) < ?`,
		hostID, ref, digest, by, time.Now().Unix(),
		hostID, ref, digest,
		hostID, MaxIgnoresPerHost)
	if err != nil {
		return fmt.Errorf("ignore: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	// Nothing inserted: already ignored, or the host is at the cap.
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM update_ignores WHERE host_id = ? AND image_ref = ? AND digest = ?`,
		hostID, ref, digest).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	return ErrTooManyIgnores
}

// Unignore shows "update available" again for digest of ref on a host
// (ErrNotFound when it was not ignored).
func (s *Store) Unignore(ctx context.Context, hostID, ref, digest string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM update_ignores WHERE host_id = ? AND image_ref = ? AND digest = ?`,
		hostID, ref, digest)
	if err != nil {
		return fmt.Errorf("unignore: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Ignored returns a host's ignored (image reference, digest) pairs.
func (s *Store) Ignored(ctx context.Context, hostID string) (map[[2]string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT image_ref, digest FROM update_ignores WHERE host_id = ?`, hostID)
	if err != nil {
		return nil, fmt.Errorf("ignored: %w", err)
	}
	defer rows.Close()
	out := map[[2]string]bool{}
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}
