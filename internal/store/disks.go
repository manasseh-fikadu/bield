package store

import (
	"context"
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
	name: "disks", raw: "disk_metrics", rollup: "disk_metrics_rollup", device: numbered,
	fine: `INSERT OR REPLACE INTO disk_metrics_rollup (device, step, ts, mount, n, used)
		SELECT device, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, mount, COUNT(*), AVG(used)
		FROM disk_metrics WHERE ` + everyDevice + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + fineMS + `, mount`,
	coarse: `INSERT OR REPLACE INTO disk_metrics_rollup (device, step, ts, mount, n, used)
		SELECT device, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, mount, SUM(n), ` + weighted("used") + `
		FROM disk_metrics_rollup WHERE ` + everyDevice + ` AND step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + coarseMS + `, mount`,
}

// addDisks records with nums how full the disks of rows were.
func addDisks(ctx context.Context, nums *numbers, rows []MetricsRow) error {
	stmt, err := nums.tx.PrepareContext(ctx, "INSERT OR REPLACE INTO disk_metrics (ts, device, mount, used) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Disks) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, d := range r.Disks {
			name, err := nums.name(ctx, kindDisk, d.Mount, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), device, name, d.Used); err != nil {
				return err
			}
		}
	}
	return nil
}

// addDiskRollups records with nums how full the disks of rows were.
func addDiskRollups(ctx context.Context, nums *numbers, rows []MetricsRollup) error {
	stmt, err := nums.tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO disk_metrics_rollup (device, step, ts, mount, n, used) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Disks) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, d := range r.Disks {
			name, err := nums.name(ctx, kindDisk, d.Mount, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, device, int64(r.Step/time.Second), r.At.UnixMilli(), name, r.N, d.Used); err != nil {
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
		SELECT h.name, bucket, used FROM (
			SELECT mount, ts / ?1 * ?1 AS bucket, `+weighted("used")+` AS used
			FROM disk_metrics_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY mount, bucket
			UNION ALL
			SELECT mount, ts / ?1 * ?1 AS bucket, AVG(used)
			FROM disk_metrics WHERE `+numbered+` AND ts >= ?5
			GROUP BY mount, bucket
		) JOIN history_names h ON h.id = mount
		ORDER BY h.name, bucket`,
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
