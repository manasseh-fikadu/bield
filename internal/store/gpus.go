package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// A GPUValue is what one of a device's GPUs did. A field is nil if the GPU
// doesn't say.
type GPUValue struct {
	// GPU is its name, such as "AMD Radeon RX 7800 XT".
	GPU string
	// Usage is the percentage of time it was busy, and Mem how full its own
	// memory was, in percent.
	Usage, Mem *float64
	// Power is in watts, and Temp in degrees Celsius.
	Power, Temp *float64
}

// A GPUBucket averages a GPU over one span of time.
type GPUBucket struct {
	GPUValue
	// Start is when the span starts.
	Start time.Time
}

var gpusSeries = series{
	name: "gpus", raw: "gpu_metrics", rollup: "gpu_metrics_rollup", device: numbered,
	fine: `INSERT OR REPLACE INTO gpu_metrics_rollup (device, step, ts, gpu, usage, usage_n, mem, mem_n, power, power_n, temp, temp_n)
		SELECT device, ` + fineS + `, ts / ` + fineMS + ` * ` + fineMS + `, gpu,
			AVG(usage), COUNT(usage), AVG(mem), COUNT(mem), AVG(power), COUNT(power), AVG(temp), COUNT(temp)
		FROM gpu_metrics WHERE ` + everyDevice + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + fineMS + `, gpu`,
	coarse: `INSERT OR REPLACE INTO gpu_metrics_rollup (device, step, ts, gpu, usage, usage_n, mem, mem_n, power, power_n, temp, temp_n)
		SELECT device, ` + coarseS + `, ts / ` + coarseMS + ` * ` + coarseMS + `, gpu,
			` + weightedGPU(", SUM(%s_n)") + `
		FROM gpu_metrics_rollup WHERE ` + everyDevice + ` AND step = ` + fineS + ` AND ts >= ?1 AND ts < ?2 GROUP BY device, ts / ` + coarseMS + `, gpu`,
}

// weightedGPU averages the columns of the GPUs' rollup, each over the samples
// that had it, since a GPU that's asleep only says its usage. After each one
// comes more, with the column's name.
func weightedGPU(more string) string {
	var out []string
	for _, col := range []string{"usage", "mem", "power", "temp"} {
		out = append(out, "SUM("+col+" * "+col+"_n) / NULLIF(SUM("+col+"_n), 0)"+strings.ReplaceAll(more, "%s", col))
	}
	return strings.Join(out, ", ")
}

// addGPUs records with nums the GPUs of rows.
func addGPUs(ctx context.Context, nums *numbers, rows []MetricsRow) error {
	stmt, err := nums.tx.PrepareContext(ctx, "INSERT OR REPLACE INTO gpu_metrics (ts, device, gpu, usage, mem, power, temp) VALUES (?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.GPUs) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		for _, g := range r.GPUs {
			name, err := nums.name(ctx, kindGPU, g.GPU, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, r.At.UnixMilli(), device, name, g.Usage, g.Mem, g.Power, g.Temp); err != nil {
				return err
			}
		}
	}
	return nil
}

// addGPURollups records with nums the GPUs of rows.
func addGPURollups(ctx context.Context, nums *numbers, rows []MetricsRollup) error {
	stmt, err := nums.tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO gpu_metrics_rollup (device, step, ts, gpu, usage, usage_n, mem, mem_n, power, power_n, temp, temp_n) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if len(r.GPUs) == 0 {
			continue
		}
		device, err := nums.device(ctx, r.DeviceID, r.At)
		if err != nil {
			return err
		}
		n := func(v *float64) int {
			if v == nil {
				return 0
			}
			return r.N
		}
		for _, g := range r.GPUs {
			name, err := nums.name(ctx, kindGPU, g.GPU, r.At)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, device, int64(r.Step/time.Second), r.At.UnixMilli(), name,
				g.Usage, n(g.Usage), g.Mem, n(g.Mem), g.Power, n(g.Power), g.Temp, n(g.Temp)); err != nil {
				return err
			}
		}
	}
	return nil
}

// GPUHistory averages a device's GPUs since a time, as MetricsHistory does for
// its metrics: by name, and each one's buckets oldest first.
func (s *Store) GPUHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]GPUBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, gpusSeries, deviceID, since, size)
	// Without buckets to read, step is 0, which no bucket has.
	//nolint:gosec // G202: weightedGPU is made of the columns' names.
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.name, bucket, usage, mem, power, temp FROM (
			SELECT gpu, ts / ?1 * ?1 AS bucket, `+weightedGPU(" AS %s")+`
			FROM gpu_metrics_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY gpu, bucket
			UNION ALL
			SELECT gpu, ts / ?1 * ?1 AS bucket, AVG(usage), AVG(mem), AVG(power), AVG(temp)
			FROM gpu_metrics WHERE `+numbered+` AND ts >= ?5
			GROUP BY gpu, bucket
		) JOIN history_names h ON h.id = gpu
		ORDER BY h.name, bucket`,
		size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(max(sp.step, time.Millisecond)).UnixMilli(), sp.cut.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read the GPUs' history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []GPUBucket
	for rows.Next() {
		var (
			b     GPUBucket
			start int64
		)
		if err := rows.Scan(&b.GPU, &start, &b.Usage, &b.Mem, &b.Power, &b.Temp); err != nil {
			return nil, fmt.Errorf("read the GPUs' history: %w", err)
		}
		b.Start = time.UnixMilli(start)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the GPUs' history: %w", err)
	}
	return out, nil
}
