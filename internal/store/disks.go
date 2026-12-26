package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// A DiskUse is how full one of a device's disks was, besides the one that
// holds /.
type DiskUse struct {
	// Mount is where the disk is mounted, such as /data or D:.
	Mount string
	// Used is the percentage of it that was used.
	Used float64
}

// A DiskBucket averages how full a disk was over one span of time.
type DiskBucket struct {
	DiskUse
	// Start is when the span starts.
	Start time.Time
}

var disksSeries = series{
	name: "disks", raw: "disk_metrics", rollup: "disk_metrics_rollup",
	fine: `INSERT OR REPLACE INTO disk_metrics_rollup (device_id, step, ts, mount, n, used)
		SELECT device_id, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, mount, COUNT(*), AVG(used)
		FROM disk_metrics WHERE ts >= ?1 AND ts < ?2 GROUP BY device_id, ts / ` + fineMS + `, mount`,
	coarse: `INSERT OR REPLACE INTO disk_metrics_rollup (device_id, step, ts, mount, n, used)
		SELECT device_id, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, mount, SUM(n), ` + weighted("used") + `
		FROM disk_metrics_rollup WHERE step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device_id, ts / ` + coarseMS + `, mount`,
}

// addDisks records in tx how full the disks of rows were.
func addDisks(ctx context.Context, tx *sql.Tx, rows []MetricsRow) error {
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO disk_metrics (ts, device_id, mount, used) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		for _, d := range r.Disks {
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), r.DeviceID, d.Mount, d.Used); err != nil {
				return err
			}
		}
	}
	return nil
}

// addDiskRollups records in tx how full the disks of rows were.
func addDiskRollups(ctx context.Context, tx *sql.Tx, rows []MetricsRollup) error {
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO disk_metrics_rollup (device_id, step, ts, mount, n, used) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		for _, d := range r.Disks {
			if _, err := stmt.ExecContext(ctx, r.DeviceID, int64(r.Step/time.Second), r.At.UnixMilli(), d.Mount, r.N, d.Used); err != nil {
				return err
			}
		}
	}
	return nil
}

// DiskHistory averages how full a device's disks were since a time, as
// MetricsHistory does for its metrics: by mount point, and each disk's
// buckets oldest first.
func (s *Store) DiskHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]DiskBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, disksSeries, deviceID, since, size)
	// Without buckets to read, step is 0, which no bucket has.
	//nolint:gosec // G202: weighted takes a column's name.
	rows, err := s.db.QueryContext(ctx, `
		SELECT mount, ts / ?1 * ?1 AS bucket, `+weighted("used")+`
		FROM disk_metrics_rollup WHERE device_id = ?2 AND step = ?3 AND ts >= ?4 AND ts < ?5
		GROUP BY mount, bucket
		UNION ALL
		SELECT mount, ts / ?1 * ?1 AS bucket, AVG(used)
		FROM disk_metrics WHERE device_id = ?2 AND ts >= ?5
		GROUP BY mount, bucket
		ORDER BY mount, bucket`,
		size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(max(sp.step, time.Millisecond)).UnixMilli(), sp.cut.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read the disks' history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DiskBucket
	for rows.Next() {
		var (
			b     DiskBucket
			start int64
		)
		if err := rows.Scan(&b.Mount, &start, &b.Used); err != nil {
			return nil, fmt.Errorf("read the disks' history: %w", err)
		}
		b.Start = time.UnixMilli(start)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the disks' history: %w", err)
	}
	return out, nil
}
