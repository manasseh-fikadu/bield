package store

import (
	"context"
	"fmt"
	"math"
	"time"
)

// A DriveIO is what a device read from and wrote to one of its physical
// drives, in bytes per second.
type DriveIO struct {
	// Drive is the system's name for it, such as nvme0n1, disk0 or C:.
	Drive       string
	Read, Write float64
}

// A DriveBucket averages a drive's reads and writes over one span of time.
type DriveBucket struct {
	DriveIO
	// Start is when the span starts.
	Start time.Time
}

// The rows have whole bytes, since SQLite keeps those in less than half the space
// of a number with a fraction.
var drivesSeries = series{
	name: "drives", raw: "drive_metrics", rollup: "drive_metrics_rollup", device: numbered,
	fine: `INSERT OR REPLACE INTO drive_metrics_rollup (device, step, ts, drive, n, read, write)
		SELECT device, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, drive, COUNT(*), ROUND(AVG(read)), ROUND(AVG(write))
		FROM drive_metrics WHERE ` + everyDevice + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + fineMS + `, drive`,
	coarse: `INSERT OR REPLACE INTO drive_metrics_rollup (device, step, ts, drive, n, read, write)
		SELECT device, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, drive, SUM(n), ROUND(` + weighted("read") + `), ROUND(` + weighted("write") + `)
		FROM drive_metrics_rollup WHERE ` + everyDevice + ` AND step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + coarseMS + `, drive`,
}

// addDrives records with nums the reads and writes of the drives of rows.
func addDrives(ctx context.Context, nums *numbers, rows []MetricsRow) error {
	stmt, err := nums.tx.PrepareContext(ctx, "INSERT OR REPLACE INTO drive_metrics (ts, device, drive, read, write) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Drives) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, d := range r.Drives {
			name, err := nums.name(ctx, kindDrive, d.Drive, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), device, name, math.Round(d.Read), math.Round(d.Write)); err != nil {
				return err
			}
		}
	}
	return nil
}

// addDriveRollups records with nums the reads and writes of the drives of rows.
func addDriveRollups(ctx context.Context, nums *numbers, rows []MetricsRollup) error {
	stmt, err := nums.tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO drive_metrics_rollup (device, step, ts, drive, n, read, write) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Drives) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, d := range r.Drives {
			name, err := nums.name(ctx, kindDrive, d.Drive, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, device, int64(r.Step/time.Second), r.At.UnixMilli(), name, r.N, math.Round(d.Read), math.Round(d.Write)); err != nil {
				return err
			}
		}
	}
	return nil
}

// DriveHistory averages a device's reads and writes since a time, as
// MetricsHistory does for its metrics: by drive, and each drive's buckets
// oldest first.
func (s *Store) DriveHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]DriveBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, drivesSeries, deviceID, since, size)
	// Without buckets to read, step is 0, which no bucket has.
	//nolint:gosec // G202: weighted takes a column's name.
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.name, bucket, read, write FROM (
			SELECT drive, ts / ?1 * ?1 AS bucket, `+weighted("read")+` AS read, `+weighted("write")+` AS write
			FROM drive_metrics_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY drive, bucket
			UNION ALL
			SELECT drive, ts / ?1 * ?1 AS bucket, AVG(read), AVG(write)
			FROM drive_metrics WHERE `+numbered+` AND ts >= ?5
			GROUP BY drive, bucket
		) JOIN history_names h ON h.id = drive
		ORDER BY h.name, bucket`,
		size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(max(sp.step, time.Millisecond)).UnixMilli(), sp.cut.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read the drives' history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DriveBucket
	for rows.Next() {
		var (
			b     DriveBucket
			start int64
		)
		if err := rows.Scan(&b.Drive, &start, &b.Read, &b.Write); err != nil {
			return nil, fmt.Errorf("read the drives' history: %w", err)
		}
		b.Start = time.UnixMilli(start)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the drives' history: %w", err)
	}
	return out, nil
}
