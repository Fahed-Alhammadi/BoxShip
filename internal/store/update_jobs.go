package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Update jobs (Milestone 6, migration 0005). The store keeps the storable
// form only; internal/updates owns the job model and converts (the store
// must not import it, since internal/updates imports the store).

// MaxJobDetail caps the JSON detail ({steps, items}) of one job.
const MaxJobDetail = 256 << 10

// ErrJobTooLarge refuses a job whose detail exceeds MaxJobDetail.
var ErrJobTooLarge = errors.New("job detail too large")

// Job statuses as stored (the CHECK of update_jobs).
const (
	JobRunning     = "running"
	JobDone        = "done"
	JobFailed      = "failed"
	JobRolledBack  = "rolled-back"
	JobHandedOver  = "handed-over"
	JobInterrupted = "interrupted"
)

// JobRecord is one row of update_jobs.
type JobRecord struct {
	ID        string
	Kind      string
	HostID    string // "" = none (agents-all)
	Target    string
	Status    string
	Error     string
	Detail    []byte // JSON {steps, items}; nil stores "{}"
	StartedBy *int64 // nil = unknown or deleted user
	StartedAt time.Time
	EndedAt   *time.Time
}

// InterruptedJobError is the error stored on a job the server stopped in
// the middle of.
const InterruptedJobError = "BoxShip stopped while this update ran"

// SaveJob inserts or replaces a job (by ID).
func (s *Store) SaveJob(ctx context.Context, j JobRecord) error {
	detail := j.Detail
	if detail == nil {
		detail = []byte("{}")
	}
	if len(detail) > MaxJobDetail {
		return ErrJobTooLarge
	}
	var ended any
	if j.EndedAt != nil {
		ended = j.EndedAt.Unix()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO update_jobs
		(id, kind, host_id, target, status, error, detail, started_by, started_at, ended_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, host_id = excluded.host_id,
			target = excluded.target, status = excluded.status, error = excluded.error,
			detail = excluded.detail, started_by = excluded.started_by,
			started_at = excluded.started_at, ended_at = excluded.ended_at`,
		j.ID, j.Kind, nullString(j.HostID), j.Target, j.Status, j.Error, string(detail),
		nullInt64(j.StartedBy), j.StartedAt.Unix(), ended)
	if err != nil {
		return fmt.Errorf("save update job: %w", err)
	}
	return nil
}

const jobColumns = `id, kind, host_id, target, status, error, detail, started_by, started_at, ended_at`

func scanJob(sc interface{ Scan(...any) error }) (JobRecord, error) {
	var (
		j         JobRecord
		host      sql.NullString
		detail    string
		by, ended sql.NullInt64
		started   int64
	)
	if err := sc.Scan(&j.ID, &j.Kind, &host, &j.Target, &j.Status, &j.Error, &detail, &by, &started, &ended); err != nil {
		return JobRecord{}, err
	}
	j.HostID = host.String
	j.Detail = []byte(detail)
	if by.Valid {
		v := by.Int64
		j.StartedBy = &v
	}
	j.StartedAt = time.Unix(started, 0).UTC()
	if ended.Valid {
		e := time.Unix(ended.Int64, 0).UTC()
		j.EndedAt = &e
	}
	return j, nil
}

// Job returns a job by ID (ErrNotFound).
func (s *Store) Job(ctx context.Context, id string) (JobRecord, error) {
	j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM update_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return JobRecord{}, ErrNotFound
	}
	return j, err
}

// HostJobs returns the newest jobs of a host, newest first (at most limit,
// 1-500).
func (s *Store) HostJobs(ctx context.Context, hostID string, limit int) ([]JobRecord, error) {
	return s.queryJobs(ctx, `SELECT `+jobColumns+` FROM update_jobs WHERE host_id = ?
		ORDER BY started_at DESC, rowid DESC LIMIT ?`, hostID, clampLimit(limit))
}

// RecentJobs returns the newest jobs of the given kinds (all kinds when
// none), newest first (at most limit, 1-500).
func (s *Store) RecentJobs(ctx context.Context, limit int, kinds ...string) ([]JobRecord, error) {
	if len(kinds) == 0 {
		return s.queryJobs(ctx, `SELECT `+jobColumns+` FROM update_jobs
			ORDER BY started_at DESC, rowid DESC LIMIT ?`, clampLimit(limit))
	}
	q := `SELECT ` + jobColumns + ` FROM update_jobs WHERE kind IN (?` + repeatPlaceholders(len(kinds)-1) + `)
		ORDER BY started_at DESC, rowid DESC LIMIT ?`
	args := make([]any, 0, len(kinds)+1)
	for _, k := range kinds {
		args = append(args, k)
	}
	return s.queryJobs(ctx, q, append(args, clampLimit(limit))...)
}

// JobsWithStatus returns every job with that status, oldest first.
func (s *Store) JobsWithStatus(ctx context.Context, status string) ([]JobRecord, error) {
	return s.queryJobs(ctx, `SELECT `+jobColumns+` FROM update_jobs WHERE status = ?
		ORDER BY started_at, rowid`, status)
}

func (s *Store) queryJobs(ctx context.Context, q string, args ...any) ([]JobRecord, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRecord
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// InterruptRunningJobs marks every 'running' job 'interrupted' (ended now,
// with InterruptedJobError). 'handed-over' jobs are left for the
// self-update collector. It returns how many changed.
func (s *Store) InterruptRunningJobs(ctx context.Context, now time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE update_jobs SET status = 'interrupted', ended_at = ?,
		error = CASE WHEN error = '' THEN ? ELSE error END WHERE status = 'running'`, now.Unix(), InterruptedJobError)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// PruneJobs keeps the newest keep jobs and deletes the others. Running and
// handed-over jobs are never deleted.
func (s *Store) PruneJobs(ctx context.Context, keep int) error {
	if keep < 0 {
		keep = 0
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM update_jobs WHERE status NOT IN ('running','handed-over')
		AND id NOT IN (SELECT id FROM update_jobs ORDER BY started_at DESC, rowid DESC LIMIT ?)`, keep)
	return err
}

func clampLimit(n int) int { return min(max(n, 1), 500) }

func repeatPlaceholders(n int) string {
	b := make([]byte, 0, 3*n)
	for range n {
		b = append(b, ", ?"...)
	}
	return string(b)
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
