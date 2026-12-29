package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// HubID is the device ID that the history of the machine Bield runs on is
// kept under. That machine can be Bield's own node, or a peer in embedded
// mode, and the node can change, but its history stays in one place.
const HubID = "hub"

// A MetricsRow is what a device was doing at one moment. A value is nil if
// the device didn't report it.
type MetricsRow struct {
	DeviceID string
	At       time.Time
	// CPU is the percentage of time the CPUs were busy.
	CPU *float64
	// Mem and Disk are the percentages of memory and of / that were used.
	Mem, Disk *float64
	// Load1 is the 1-minute load average.
	Load1 *float64
	// NetRx and NetTx are bytes per second received and sent.
	NetRx, NetTx *float64
	// Temp is in degrees Celsius.
	Temp *float64
	// Battery is how charged the battery was, in percent.
	Battery *float64
	// Disks are the device's other disks.
	Disks []DiskUse
	// Drives are what it read from and wrote to its drives.
	Drives []DriveIO
	// Sensors are its temperature sensors and fans.
	Sensors []SensorValue
	// GPUs are what its GPUs did.
	GPUs []GPUValue
}

// AddMetrics records rows for their devices' history. A row for a moment that the
// device already has one of is left out: after a restart, Bield gets an agent's
// latest report again, without its network speeds.
func (s *Store) AddMetrics(ctx context.Context, rows []MetricsRow) error {
	if len(rows) == 0 {
		return nil
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO metrics (ts, device, cpu, mem, disk, load1, net_rx, net_tx, temp, battery)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (device, ts) DO NOTHING`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		nums := newNumbers(tx)
		for _, r := range rows {
			device, err := nums.device(ctx, r.DeviceID, r.At)
			if err != nil {
				return err
			}
			_, err = stmt.ExecContext(ctx, r.At.UnixMilli(), device,
				nullFloat(r.CPU), nullFloat(r.Mem), nullFloat(r.Disk), nullFloat(r.Load1),
				nullFloat(r.NetRx), nullFloat(r.NetTx), nullFloat(r.Temp), nullFloat(r.Battery))
			if err != nil {
				return err
			}
		}
		if err := addDisks(ctx, nums, rows); err != nil {
			return err
		}
		if err := addDrives(ctx, nums, rows); err != nil {
			return err
		}
		if err := addSensors(ctx, nums, rows); err != nil {
			return err
		}
		return addGPUs(ctx, nums, rows)
	})
	if err != nil {
		return fmt.Errorf("record metrics: %w", err)
	}
	return nil
}

// A MetricsBucket averages a device's metrics over one span of time. A value
// is nil if no row in the span had it.
type MetricsBucket struct {
	// Start is when the span starts.
	Start time.Time
	// The values are as in MetricsRow.
	CPU, Mem, Disk, Load1, NetRx, NetTx, Temp, Battery *float64
}

// MetricsHistory averages a device's metrics since a time, in buckets of the
// given size, oldest first. Buckets with no rows are left out. Each bucket
// starts at a multiple of size since the Unix epoch.
//
// Raw samples only go back RawKeep, so the history is read from the buckets that
// Bield folds them into, if size is a multiple of their length: five minutes,
// or an hour. That's faster too, and the raw samples only fill in what isn't
// in a bucket yet.
func (s *Store) MetricsHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]MetricsBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, metricsSeries, deviceID, since, size)
	var out []MetricsBucket
	if sp.step > 0 && since.Before(sp.cut) {
		var err error
		out, err = s.metricsBuckets(ctx, `
			SELECT ts / ?1 * ?1 AS bucket, `+weighted("cpu")+`, `+weighted("mem")+`, `+weighted("disk")+`, `+weighted("load1")+`,
				`+weighted("net_rx")+`, `+weighted("net_tx")+`, `+weighted("temp")+`, `+weighted("battery")+`
			FROM metrics_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY bucket ORDER BY bucket`,
			size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(sp.step).UnixMilli(), sp.cut.UnixMilli())
		if err != nil {
			return nil, err
		}
	}
	raw, err := s.metricsBuckets(ctx, `
		SELECT ts / ?1 * ?1 AS bucket, AVG(cpu), AVG(mem), AVG(disk), AVG(load1),
			AVG(net_rx), AVG(net_tx), AVG(temp), AVG(battery)
		FROM metrics WHERE `+numbered+` AND ts >= ?3
		GROUP BY bucket ORDER BY bucket`,
		size.Milliseconds(), deviceID, sp.cut.UnixMilli())
	if err != nil {
		return nil, err
	}
	return append(out, raw...), nil
}

// metricsBuckets runs a query for buckets: each has its start and the
// values of a MetricsBucket.
func (s *Store) metricsBuckets(ctx context.Context, query string, args ...any) ([]MetricsBucket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read the metrics history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []MetricsBucket
	for rows.Next() {
		var (
			start                                              int64
			cpu, mem, disk, load1, netRx, netTx, temp, battery sql.NullFloat64
		)
		if err := rows.Scan(&start, &cpu, &mem, &disk, &load1, &netRx, &netTx, &temp, &battery); err != nil {
			return nil, fmt.Errorf("read the metrics history: %w", err)
		}
		out = append(out, MetricsBucket{
			Start: time.UnixMilli(start),
			CPU:   floatPtr(cpu), Mem: floatPtr(mem), Disk: floatPtr(disk), Load1: floatPtr(load1),
			NetRx: floatPtr(netRx), NetTx: floatPtr(netTx), Temp: floatPtr(temp), Battery: floatPtr(battery),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the metrics history: %w", err)
	}
	return out, nil
}

func nullFloat(f *float64) sql.NullFloat64 {
	if f == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *f, Valid: true}
}

func floatPtr(f sql.NullFloat64) *float64 {
	if !f.Valid {
		return nil
	}
	return &f.Float64
}
