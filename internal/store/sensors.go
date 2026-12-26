package store

import (
	"context"
	"database/sql"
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
	name: "sensors", raw: "sensor_metrics", rollup: "sensor_metrics_rollup",
	fine: `INSERT OR REPLACE INTO sensor_metrics_rollup (device_id, step, ts, kind, sensor, n, value)
		SELECT device_id, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, kind, sensor, COUNT(*), AVG(value)
		FROM sensor_metrics WHERE ts >= ?1 AND ts < ?2 GROUP BY device_id, ts / ` + fineMS + `, kind, sensor`,
	coarse: `INSERT OR REPLACE INTO sensor_metrics_rollup (device_id, step, ts, kind, sensor, n, value)
		SELECT device_id, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, kind, sensor, SUM(n), ` + weighted("value") + `
		FROM sensor_metrics_rollup WHERE step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device_id, ts / ` + coarseMS + `, kind, sensor`,
}

// addSensors records in tx the sensors of rows.
func addSensors(ctx context.Context, tx *sql.Tx, rows []MetricsRow) error {
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO sensor_metrics (ts, device_id, kind, sensor, value) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		for _, v := range r.Sensors {
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), r.DeviceID, string(v.Kind), v.Sensor, v.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

// addSensorRollups records in tx the sensors of rows.
func addSensorRollups(ctx context.Context, tx *sql.Tx, rows []MetricsRollup) error {
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO sensor_metrics_rollup (device_id, step, ts, kind, sensor, n, value) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		for _, v := range r.Sensors {
			if _, err := stmt.ExecContext(ctx, r.DeviceID, int64(r.Step/time.Second), r.At.UnixMilli(), string(v.Kind), v.Sensor, r.N, v.Value); err != nil {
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
		SELECT kind, sensor, ts / ?1 * ?1 AS bucket, `+weighted("value")+`
		FROM sensor_metrics_rollup WHERE device_id = ?2 AND step = ?3 AND ts >= ?4 AND ts < ?5
		GROUP BY kind, sensor, bucket
		UNION ALL
		SELECT kind, sensor, ts / ?1 * ?1 AS bucket, AVG(value)
		FROM sensor_metrics WHERE device_id = ?2 AND ts >= ?5
		GROUP BY kind, sensor, bucket
		ORDER BY kind, sensor, bucket`,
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
