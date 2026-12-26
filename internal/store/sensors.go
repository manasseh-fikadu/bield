package store

import (
	"context"
	"fmt"
	"time"
)

// A SensorKind says what a sensor measures.
type SensorKind string

const (
	// SensorTemp is a temperature, in degrees Celsius.
	SensorTemp SensorKind = "temp"
	// SensorFan is how fast a fan turns, in turns a minute.
	SensorFan SensorKind = "fan"
)

// A SensorValue is what one of a device's temperature sensors or fans said.
type SensorValue struct {
	Kind SensorKind
	// Sensor is its name, such as "CPU Tctl" or "nct6798 fan2".
	Sensor string
	Value  float64
}

// A SensorBucket averages a sensor over one span of time.
type SensorBucket struct {
	SensorValue
	// Start is when the span starts.
	Start time.Time
}

var sensorsSeries = series{
	name: "sensors", raw: "sensor_metrics", rollup: "sensor_metrics_rollup", device: numbered,
	fine: `INSERT OR REPLACE INTO sensor_metrics_rollup (device, step, ts, sensor, n, value)
		SELECT device, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, sensor, COUNT(*), AVG(value)
		FROM sensor_metrics WHERE ` + everyDevice + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + fineMS + `, sensor`,
	coarse: `INSERT OR REPLACE INTO sensor_metrics_rollup (device, step, ts, sensor, n, value)
		SELECT device, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, sensor, SUM(n), ` + weighted("value") + `
		FROM sensor_metrics_rollup WHERE ` + everyDevice + ` AND step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + coarseMS + `, sensor`,
}

// addSensors records with nums the sensors of rows.
func addSensors(ctx context.Context, nums *numbers, rows []MetricsRow) error {
	stmt, err := nums.tx.PrepareContext(ctx, "INSERT OR REPLACE INTO sensor_metrics (ts, device, sensor, value) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Sensors) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, v := range r.Sensors {
			name, err := nums.name(ctx, string(v.Kind), v.Sensor, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), device, name, v.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

// addSensorRollups records with nums the sensors of rows.
func addSensorRollups(ctx context.Context, nums *numbers, rows []MetricsRollup) error {
	stmt, err := nums.tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO sensor_metrics_rollup (device, step, ts, sensor, n, value) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.Sensors) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, v := range r.Sensors {
			name, err := nums.name(ctx, string(v.Kind), v.Sensor, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, device, int64(r.Step/time.Second), r.At.UnixMilli(), name, r.N, v.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

// SensorHistory averages a device's temperature sensors and fans since a time,
// as MetricsHistory does for its metrics: by kind and name, and each one's
// buckets oldest first.
func (s *Store) SensorHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]SensorBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, sensorsSeries, deviceID, since, size)
	// Without buckets to read, step is 0, which no bucket has.
	//nolint:gosec // G202: weighted takes a column's name.
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.kind, h.name, bucket, value FROM (
			SELECT sensor, ts / ?1 * ?1 AS bucket, `+weighted("value")+` AS value
			FROM sensor_metrics_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY sensor, bucket
			UNION ALL
			SELECT sensor, ts / ?1 * ?1 AS bucket, AVG(value)
			FROM sensor_metrics WHERE `+numbered+` AND ts >= ?5
			GROUP BY sensor, bucket
		) JOIN history_names h ON h.id = sensor
		ORDER BY h.kind, h.name, bucket`,
		size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(max(sp.step, time.Millisecond)).UnixMilli(), sp.cut.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read the sensors' history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SensorBucket
	for rows.Next() {
		var (
			b     SensorBucket
			start int64
		)
		if err := rows.Scan(&b.Kind, &b.Sensor, &start, &b.Value); err != nil {
			return nil, fmt.Errorf("read the sensors' history: %w", err)
		}
		b.Start = time.UnixMilli(start)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the sensors' history: %w", err)
	}
	return out, nil
}
