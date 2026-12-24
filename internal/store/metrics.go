package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
)

// Metrics history (Milestone 5, migration 0004). The collector writes one
// row per host and per container per tick, keyed by the server's clock
// (ts), so a host can add at most one row per series per tick: (series,
// ts) is the primary key and duplicates are ignored. Container series are
// keyed by name, so history survives a recreate. This file returns store
// types only; internal/metrics converts them (the store must not import it).

// MetricsMaxPoints caps the rows of one history query.
const MetricsMaxPoints = 360

// MetricHostRow is one host sample (or one bucket of a history query).
// Nil fields were not measured.
type MetricHostRow struct {
	HostID                                                      string
	TS                                                          int64
	CPU, Load1, NetRx, NetTx                                    *float64
	MemUsed, MemTotal, SwapUsed, SwapTotal, DiskUsed, DiskTotal *int64
	Running                                                     *int
}

// MetricContainerRow is one container sample (or bucket), with the series
// it belongs to.
type MetricContainerRow struct {
	HostID, Name, ContainerID            string
	TS                                   int64
	CPU, NetRx, NetTx, BlkRead, BlkWrite *float64
	MemUsed, MemLimit                    *int64
}

// MetricSeries is a container series and its samples since a time.
type MetricSeries struct {
	Name, ContainerID string
	LastSeen          int64
	Samples           []MetricContainerRow // oldest first
}

// WriteTick stores one tick in one transaction: the host rows, and the
// container rows with their series (created on first sight; container ID
// and last seen updated). A host may have at most maxSeriesPerHost series:
// rows of new names beyond that are dropped and counted. Rows of a host
// that no longer exists are skipped. Samples already stored for (series,
// ts) are kept (INSERT OR IGNORE).
func (s *Store) WriteTick(ctx context.Context, hostRows []MetricHostRow, containers []MetricContainerRow, maxSeriesPerHost int) (dropped int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// A no-op write first: a transaction that starts with a read (container
	// rows without host rows) is refused at once while another writer is
	// active, and the whole tick would be lost.
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET id = id WHERE id = 'local'`); err != nil {
		return 0, fmt.Errorf("write tick: %w", err)
	}
	if len(hostRows) > 0 {
		st, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO metric_host
			(host_id, ts, cpu, load1, mem_used, mem_total, swap_used, swap_total, net_rx, net_tx, disk_used, disk_total, running)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM hosts WHERE id = ?)`)
		if err != nil {
			return 0, err
		}
		defer st.Close()
		for _, r := range hostRows {
			if _, err := st.ExecContext(ctx, r.HostID, r.TS, nf(r.CPU), nf(r.Load1), ni(r.MemUsed), ni(r.MemTotal),
				ni(r.SwapUsed), ni(r.SwapTotal), nf(r.NetRx), nf(r.NetTx), ni(r.DiskUsed), ni(r.DiskTotal), nint(r.Running), r.HostID); err != nil {
				return 0, fmt.Errorf("write host sample: %w", err)
			}
		}
	}

	if len(containers) > 0 {
		dropped, err = writeContainerRows(ctx, tx, containers, maxSeriesPerHost)
		if err != nil {
			return 0, err
		}
	}
	return dropped, tx.Commit()
}

func writeContainerRows(ctx context.Context, tx *sql.Tx, rows []MetricContainerRow, maxSeries int) (int, error) {
	upd, err := tx.PrepareContext(ctx, `UPDATE metric_containers SET container_id = ?, last_seen = max(last_seen, ?) WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer upd.Close()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO metric_containers (host_id, name, container_id, last_seen) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	sample, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO metric_container_samples
		(series_id, ts, cpu, mem_used, mem_limit, net_rx, net_tx, blk_read, blk_write) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer sample.Close()

	type hostSeries struct {
		exists bool
		ids    map[string]int64
	}
	byHost := map[string]*hostSeries{}
	dropped := 0
	for _, r := range rows {
		hs := byHost[r.HostID]
		if hs == nil {
			hs = &hostSeries{ids: map[string]int64{}}
			byHost[r.HostID] = hs
			var one int
			err := tx.QueryRowContext(ctx, `SELECT 1 FROM hosts WHERE id = ?`, r.HostID).Scan(&one)
			switch {
			case err == sql.ErrNoRows:
			case err != nil:
				return 0, err
			default:
				hs.exists = true
				if err := loadSeriesIDs(ctx, tx, r.HostID, hs.ids); err != nil {
					return 0, err
				}
			}
		}
		if !hs.exists {
			continue
		}
		id, ok := hs.ids[r.Name]
		if ok {
			if _, err := upd.ExecContext(ctx, r.ContainerID, r.TS, id); err != nil {
				return 0, err
			}
		} else {
			if len(hs.ids) >= maxSeries {
				dropped++
				continue
			}
			res, err := ins.ExecContext(ctx, r.HostID, r.Name, r.ContainerID, r.TS)
			if err != nil {
				return 0, fmt.Errorf("create container series: %w", err)
			}
			if id, err = res.LastInsertId(); err != nil {
				return 0, err
			}
			hs.ids[r.Name] = id
		}
		if _, err := sample.ExecContext(ctx, id, r.TS, nf(r.CPU), ni(r.MemUsed), ni(r.MemLimit),
			nf(r.NetRx), nf(r.NetTx), nf(r.BlkRead), nf(r.BlkWrite)); err != nil {
			return 0, fmt.Errorf("write container sample: %w", err)
		}
	}
	return dropped, nil
}

func loadSeriesIDs(ctx context.Context, tx *sql.Tx, hostID string, into map[string]int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT name, id FROM metric_containers WHERE host_id = ?`, hostID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var id int64
		if err := rows.Scan(&name, &id); err != nil {
			return err
		}
		into[name] = id
	}
	return rows.Err()
}

// ContainerSeriesNames returns the names of a host's container series.
func (s *Store) ContainerSeriesNames(ctx context.Context, hostID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM metric_containers WHERE host_id = ? ORDER BY name`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// bucketCheck validates a history query's window.
func bucketCheck(from, to int64, step int) error {
	if step <= 0 || to < from {
		return fmt.Errorf("invalid history window %d-%d step %d", from, to, step)
	}
	return nil
}

const hostCols = `cpu, load1, mem_used, mem_total, swap_used, swap_total, net_rx, net_tx, disk_used, disk_total, running`

// HostHistory returns a host's samples in [from, to) averaged into
// buckets of step seconds (bucket = ts / step * step), oldest first, at
// most MetricsMaxPoints (the newest). Buckets without samples are left
// out; a value missing in every sample of a bucket stays nil.
func (s *Store) HostHistory(ctx context.Context, hostID string, from, to int64, step int) ([]MetricHostRow, error) {
	if err := bucketCheck(from, to, step); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b, cpu, load1, mem_used, mem_total, swap_used, swap_total, net_rx, net_tx, disk_used, disk_total, running FROM (
		SELECT (ts / ?) * ? AS b, AVG(cpu) AS cpu, AVG(load1) AS load1, AVG(mem_used) AS mem_used, AVG(mem_total) AS mem_total,
			AVG(swap_used) AS swap_used, AVG(swap_total) AS swap_total, AVG(net_rx) AS net_rx, AVG(net_tx) AS net_tx,
			AVG(disk_used) AS disk_used, AVG(disk_total) AS disk_total, AVG(running) AS running
		FROM metric_host WHERE host_id = ? AND ts >= ? AND ts < ? GROUP BY b ORDER BY b DESC LIMIT ?
	) ORDER BY b`, step, step, hostID, from, to, MetricsMaxPoints)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MetricHostRow
	for rows.Next() {
		r := MetricHostRow{HostID: hostID}
		var v [11]sql.NullFloat64
		if err := rows.Scan(&r.TS, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9], &v[10]); err != nil {
			return nil, err
		}
		r.CPU, r.Load1 = fp(v[0]), fp(v[1])
		r.MemUsed, r.MemTotal, r.SwapUsed, r.SwapTotal = ip(v[2]), ip(v[3]), ip(v[4]), ip(v[5])
		r.NetRx, r.NetTx = fp(v[6]), fp(v[7])
		r.DiskUsed, r.DiskTotal = ip(v[8]), ip(v[9])
		if p := ip(v[10]); p != nil {
			n := int(*p)
			r.Running = &n
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ContainerHistory is HostHistory for the container series name of a
// host. An unknown name has no samples.
func (s *Store) ContainerHistory(ctx context.Context, hostID, name string, from, to int64, step int) ([]MetricContainerRow, error) {
	if err := bucketCheck(from, to, step); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b, cpu, mem_used, mem_limit, net_rx, net_tx, blk_read, blk_write FROM (
		SELECT (s.ts / ?) * ? AS b, AVG(s.cpu) AS cpu, AVG(s.mem_used) AS mem_used, AVG(s.mem_limit) AS mem_limit,
			AVG(s.net_rx) AS net_rx, AVG(s.net_tx) AS net_tx, AVG(s.blk_read) AS blk_read, AVG(s.blk_write) AS blk_write
		FROM metric_container_samples s JOIN metric_containers c ON c.id = s.series_id
		WHERE c.host_id = ? AND c.name = ? AND s.ts >= ? AND s.ts < ? GROUP BY b ORDER BY b DESC LIMIT ?
	) ORDER BY b`, step, step, hostID, name, from, to, MetricsMaxPoints)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MetricContainerRow
	for rows.Next() {
		r := MetricContainerRow{HostID: hostID, Name: name}
		var v [7]sql.NullFloat64
		if err := rows.Scan(&r.TS, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6]); err != nil {
			return nil, err
		}
		r.CPU, r.MemUsed, r.MemLimit = fp(v[0]), ip(v[1]), ip(v[2])
		r.NetRx, r.NetTx, r.BlkRead, r.BlkWrite = fp(v[3]), fp(v[4]), fp(v[5]), fp(v[6])
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestContainers returns a host's container series seen at or after
// since, by name, each with its samples since then (oldest first).
func (s *Store) LatestContainers(ctx context.Context, hostID string, since int64) ([]MetricSeries, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.name, c.container_id, c.last_seen,
			s.ts, s.cpu, s.mem_used, s.mem_limit, s.net_rx, s.net_tx, s.blk_read, s.blk_write
		FROM metric_containers c LEFT JOIN metric_container_samples s ON s.series_id = c.id AND s.ts >= ?
		WHERE c.host_id = ? AND c.last_seen >= ? ORDER BY c.name, s.ts`, since, hostID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MetricSeries
	for rows.Next() {
		var (
			name, cid string
			seen      int64
			ts        sql.NullInt64
			cpu, rx   sql.NullFloat64
			tx, rd    sql.NullFloat64
			wr        sql.NullFloat64
			mu, ml    sql.NullInt64
		)
		if err := rows.Scan(&name, &cid, &seen, &ts, &cpu, &mu, &ml, &rx, &tx, &rd, &wr); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, MetricSeries{Name: name, ContainerID: cid, LastSeen: seen})
		}
		if !ts.Valid {
			continue
		}
		cur := &out[len(out)-1]
		cur.Samples = append(cur.Samples, MetricContainerRow{
			HostID: hostID, Name: name, ContainerID: cid, TS: ts.Int64,
			CPU: fp(cpu), MemUsed: ipi(mu), MemLimit: ipi(ml), NetRx: fp(rx), NetTx: fp(tx), BlkRead: fp(rd), BlkWrite: fp(wr),
		})
	}
	return out, rows.Err()
}

// HostSpark returns the samples of each host since a time, oldest first
// (hosts without samples are missing from the map).
func (s *Store) HostSpark(ctx context.Context, hostIDs []string, since int64) (map[string][]MetricHostRow, error) {
	out := make(map[string][]MetricHostRow, len(hostIDs))
	for _, id := range hostIDs {
		rows, err := s.db.QueryContext(ctx, `SELECT ts, `+hostCols+` FROM metric_host WHERE host_id = ? AND ts >= ? ORDER BY ts`, id, since)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r := MetricHostRow{HostID: id}
			var (
				f   [4]sql.NullFloat64
				n   [6]sql.NullInt64
				run sql.NullInt64
			)
			if err := rows.Scan(&r.TS, &f[0], &f[1], &n[0], &n[1], &n[2], &n[3], &f[2], &f[3], &n[4], &n[5], &run); err != nil {
				rows.Close()
				return nil, err
			}
			r.CPU, r.Load1, r.NetRx, r.NetTx = fp(f[0]), fp(f[1]), fp(f[2]), fp(f[3])
			r.MemUsed, r.MemTotal, r.SwapUsed, r.SwapTotal = ipi(n[0]), ipi(n[1]), ipi(n[2]), ipi(n[3])
			r.DiskUsed, r.DiskTotal = ipi(n[4]), ipi(n[5])
			if run.Valid {
				v := int(run.Int64)
				r.Running = &v
			}
			out[id] = append(out[id], r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SweepMetrics deletes samples older than before (unix seconds), per host
// and per series in batches of batch rows (each batch its own short
// transaction), then the container series not seen since before. It
// returns the number of rows deleted.
func (s *Store) SweepMetrics(ctx context.Context, before int64, batch int) (int64, error) {
	if batch <= 0 {
		batch = 5000
	}
	var deleted int64
	drain := func(q string, args ...any) error {
		for {
			res, err := s.db.ExecContext(ctx, q, append(args, batch)...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			deleted += n
			if n < int64(batch) {
				return nil
			}
		}
	}
	hostIDs, err := s.queryStrings(ctx, `SELECT DISTINCT host_id FROM metric_host`)
	if err != nil {
		return deleted, err
	}
	for _, id := range hostIDs {
		if err := drain(`DELETE FROM metric_host WHERE host_id = ? AND ts IN
			(SELECT ts FROM metric_host WHERE host_id = ? AND ts < ? LIMIT ?)`, id, id, before); err != nil {
			return deleted, err
		}
	}
	seriesIDs, err := s.queryStrings(ctx, `SELECT id FROM metric_containers`)
	if err != nil {
		return deleted, err
	}
	for _, id := range seriesIDs {
		if err := drain(`DELETE FROM metric_container_samples WHERE series_id = ? AND ts IN
			(SELECT ts FROM metric_container_samples WHERE series_id = ? AND ts < ? LIMIT ?)`, id, id, before); err != nil {
			return deleted, err
		}
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM metric_containers WHERE last_seen < ?`, before)
	if err != nil {
		return deleted, err
	}
	n, _ := res.RowsAffected()
	return deleted + n, nil
}

func (s *Store) queryStrings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteAllMetrics deletes every stored sample and series.
func (s *Store) DeleteAllMetrics(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM metric_container_samples`, `DELETE FROM metric_containers`, `DELETE FROM metric_host`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Nullable helpers.

func nf(p *float64) any {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return nil
	}
	return *p
}

func ni(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nint(p *int) any {
	if p == nil {
		return nil
	}
	return int64(*p)
}

func fp(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

// ip rounds an averaged integer column.
func ip(v sql.NullFloat64) *int64 {
	if !v.Valid || math.IsNaN(v.Float64) || math.IsInf(v.Float64, 0) {
		return nil
	}
	n := int64(math.Round(v.Float64))
	return &n
}

func ipi(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
