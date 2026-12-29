package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// DeviceSettings are what admins set for a device. The zero value is the
// defaults.
type DeviceSettings struct {
	// DisplayName is shown instead of the name the device reports, unless
	// it's "".
	DisplayName string
	// Kind is what sort of machine the device is, such as "laptop", or "" to
	// let Bield guess.
	Kind string
	// AlertOffline says whether to alert when the device goes offline, or is
	// nil for the default.
	AlertOffline *bool
	// AlertRelayed says whether to alert when the device falls from a direct
	// path to a relay, or is nil for the default.
	AlertRelayed *bool
	// AlertPings says whether to alert when the device is online but doesn't
	// answer Bield's pings, or is nil for the default.
	AlertPings *bool
	// Thresholds replace the settings' for this device.
	Thresholds ThresholdOverrides
	Notes      string
	// RunnerPorts are ports where the device's agent looks for model runners
	// besides the usual ones, or nil for none.
	RunnerPorts []int
	// ExporterPort is the port of the device's node_exporter, which Bield reads
	// its metrics from, or 0 not to.
	ExporterPort int
}

// IsZero reports whether ds are the defaults.
func (ds DeviceSettings) IsZero() bool { return reflect.ValueOf(ds).IsZero() }

// ThresholdOverrides are the thresholds an admin set for one device. A nil
// one is the settings'.
type ThresholdOverrides struct {
	// DiskWarn, DiskCritical, MemoryWarn and CPUWarn are in percent.
	DiskWarn, DiskCritical, MemoryWarn, CPUWarn *float64
	// OfflineMinutes is how long the device can be offline before an alert.
	OfflineMinutes *int
}

// Or returns o with the thresholds it leaves out taken from other.
func (o ThresholdOverrides) Or(other ThresholdOverrides) ThresholdOverrides {
	pick := func(a, b *float64) *float64 {
		if a != nil {
			return a
		}
		return b
	}
	o.DiskWarn, o.DiskCritical = pick(o.DiskWarn, other.DiskWarn), pick(o.DiskCritical, other.DiskCritical)
	o.MemoryWarn, o.CPUWarn = pick(o.MemoryWarn, other.MemoryWarn), pick(o.CPUWarn, other.CPUWarn)
	if o.OfflineMinutes == nil {
		o.OfflineMinutes = other.OfflineMinutes
	}
	return o
}

// DeviceSettings returns the settings of every device that has any, by
// device ID.
func (s *Store) DeviceSettings(ctx context.Context) (map[string]DeviceSettings, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT device_id, display_name, kind, alert_offline, alert_relayed, alert_pings, notes,
			disk_warn, disk_critical, memory_warn, cpu_warn, offline_minutes, runner_ports, exporter_port FROM device_settings`)
	if err != nil {
		return nil, fmt.Errorf("read device settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]DeviceSettings{}
	for rows.Next() {
		var (
			id       string
			ds       DeviceSettings
			alert    sql.NullBool
			relayed  sql.NullBool
			pings    sql.NullBool
			diskW    sql.NullFloat64
			diskC    sql.NullFloat64
			memory   sql.NullFloat64
			cpu      sql.NullFloat64
			offlineM sql.NullInt64
			ports    string
		)
		if err := rows.Scan(&id, &ds.DisplayName, &ds.Kind, &alert, &relayed, &pings, &ds.Notes, &diskW, &diskC, &memory, &cpu, &offlineM, &ports, &ds.ExporterPort); err != nil {
			return nil, fmt.Errorf("read device settings: %w", err)
		}
		if alert.Valid {
			ds.AlertOffline = &alert.Bool
		}
		if relayed.Valid {
			ds.AlertRelayed = &relayed.Bool
		}
		if pings.Valid {
			ds.AlertPings = &pings.Bool
		}
		ds.Thresholds = ThresholdOverrides{
			DiskWarn: floatPtr(diskW), DiskCritical: floatPtr(diskC), MemoryWarn: floatPtr(memory), CPUWarn: floatPtr(cpu),
		}
		if offlineM.Valid {
			ds.Thresholds.OfflineMinutes = new(int(offlineM.Int64))
		}
		if ds.RunnerPorts, err = parsePorts(ports); err != nil {
			return nil, fmt.Errorf("read device settings: %w", err)
		}
		out[id] = ds
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read device settings: %w", err)
	}
	return out, nil
}

// SetDeviceSettings replaces a device's settings.
func (s *Store) SetDeviceSettings(ctx context.Context, deviceID string, ds DeviceSettings) error {
	var err error
	t := ds.Thresholds
	if ds.IsZero() {
		_, err = s.db.ExecContext(ctx, "DELETE FROM device_settings WHERE device_id = ?", deviceID)
	} else {
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO device_settings (device_id, display_name, kind, alert_offline, alert_relayed, alert_pings,
				notes, disk_warn, disk_critical, memory_warn, cpu_warn, offline_minutes, runner_ports, exporter_port)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (device_id) DO UPDATE SET display_name = excluded.display_name,
				kind = excluded.kind, alert_offline = excluded.alert_offline,
				alert_relayed = excluded.alert_relayed, alert_pings = excluded.alert_pings, notes = excluded.notes,
				disk_warn = excluded.disk_warn, disk_critical = excluded.disk_critical,
				memory_warn = excluded.memory_warn, cpu_warn = excluded.cpu_warn,
				offline_minutes = excluded.offline_minutes, runner_ports = excluded.runner_ports,
				exporter_port = excluded.exporter_port`,
			deviceID, ds.DisplayName, ds.Kind, nullBool(ds.AlertOffline), nullBool(ds.AlertRelayed),
			nullBool(ds.AlertPings), ds.Notes,
			nullFloat(t.DiskWarn), nullFloat(t.DiskCritical), nullFloat(t.MemoryWarn), nullFloat(t.CPUWarn), nullInt(t.OfflineMinutes), joinPorts(ds.RunnerPorts), ds.ExporterPort)
	}
	if err != nil {
		return fmt.Errorf("save device settings: %w", err)
	}
	return nil
}

// RunnerPorts returns a device's RunnerPorts.
func (s *Store) RunnerPorts(ctx context.Context, deviceID string) ([]int, error) {
	var ports string
	err := s.db.QueryRowContext(ctx, "SELECT runner_ports FROM device_settings WHERE device_id = ?", deviceID).Scan(&ports)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the ports of model runners: %w", err)
	}
	out, err := parsePorts(ports)
	if err != nil {
		return nil, fmt.Errorf("read the ports of model runners: %w", err)
	}
	return out, nil
}

// ExporterPorts returns the ExporterPort of every device that has one, by
// device ID.
func (s *Store) ExporterPorts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT device_id, exporter_port FROM device_settings WHERE exporter_port > 0")
	if err != nil {
		return nil, fmt.Errorf("read the ports of node_exporter: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var (
			id   string
			port int
		)
		if err := rows.Scan(&id, &port); err != nil {
			return nil, fmt.Errorf("read the ports of node_exporter: %w", err)
		}
		out[id] = port
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the ports of node_exporter: %w", err)
	}
	return out, nil
}

// joinPorts writes ports as the database keeps them, such as "9000,9001".
func joinPorts(ports []int) string {
	out := make([]string, len(ports))
	for i, p := range ports {
		out[i] = strconv.Itoa(p)
	}
	return strings.Join(out, ",")
}

func parsePorts(s string) ([]int, error) {
	if s == "" {
		return nil, nil
	}
	var out []int
	for f := range strings.SplitSeq(s, ",") {
		p, err := strconv.Atoi(f)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func nullBool(b *bool) sql.NullBool {
	if b == nil {
		return sql.NullBool{}
	}
	return sql.NullBool{Bool: *b, Valid: true}
}

func nullInt(n *int) sql.NullInt64 {
	if n == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*n), Valid: true}
}

// A Ping is the outcome of pinging a device once.
type Ping struct {
	DeviceID string
	At       time.Time
	// Replied reports whether a reply came back.
	Replied bool
	// Direct reports whether the reply came straight from the device, not
	// through a relay.
	Direct bool
	// RTT is the round trip, if a reply came back.
	RTT time.Duration
}

// AddPings records pings for their devices' history.
func (s *Store) AddPings(ctx context.Context, pings []Ping) error {
	if len(pings) == 0 {
		return nil
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO pings (ts, device, rtt_ms) VALUES (?, ?, ?) ON CONFLICT (device, ts) DO NOTHING")
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		nums := newNumbers(tx)
		for _, p := range pings {
			device, err := nums.device(ctx, p.DeviceID, p.At)
			if err != nil {
				return err
			}
			rtt := sql.NullFloat64{Float64: ms(p.RTT), Valid: p.Replied}
			if _, err := stmt.ExecContext(ctx, p.At.UnixMilli(), device, rtt); err != nil {
				return err
			}
			if p.Replied && p.Direct {
				_, err := tx.ExecContext(ctx, `INSERT INTO direct_paths (device_id, at) VALUES (?, ?)
					ON CONFLICT (device_id) DO UPDATE SET at = max(at, excluded.at)`, p.DeviceID, p.At.UnixMilli())
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("record pings: %w", err)
	}
	return nil
}

// directPathsKeep is how long Bield remembers when a device was last direct.
const directPathsKeep = 30 * 24 * time.Hour

// DirectPaths returns when each device last answered a ping directly, not
// through a relay, by device ID. Devices that haven't for directPathsKeep may
// be left out.
func (s *Store) DirectPaths(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT device_id, at FROM direct_paths")
	if err != nil {
		return nil, fmt.Errorf("read direct paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var (
			id string
			at int64
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("read direct paths: %w", err)
		}
		out[id] = time.UnixMilli(at)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read direct paths: %w", err)
	}
	return out, nil
}

// RTTBucket sums up the pings of a device in one span of time.
type RTTBucket struct {
	// Start is when the span starts.
	Start time.Time
	// Pings is how many pings were sent, and Replies how many got a reply.
	Pings, Replies int
	// RTT is the average round trip of the pings that got a reply.
	RTT time.Duration
}

// RTTHistory sums up the pings of a device since a time, in buckets of the
// given size, oldest first. Buckets with no pings are left out. Each bucket
// starts at a multiple of size since the Unix epoch. As MetricsHistory does,
// it reads what's older than the raw pings from the buckets they're folded
// into.
func (s *Store) RTTHistory(ctx context.Context, deviceID string, since time.Time, size time.Duration) ([]RTTBucket, error) {
	if size.Milliseconds() <= 0 {
		return nil, fmt.Errorf("bucket size %v is under a millisecond", size)
	}
	sp := s.spanFor(ctx, pingsSeries, deviceID, since, size)
	var out []RTTBucket
	if sp.step > 0 && since.Before(sp.cut) {
		var err error
		out, err = s.rttBuckets(ctx, `
			SELECT ts / ?1 * ?1 AS bucket, SUM(pings), SUM(replies), COALESCE(SUM(rtt_ms * replies) / NULLIF(SUM(replies), 0), 0)
			FROM pings_rollup WHERE `+numbered+` AND step = ?3 AND ts >= ?4 AND ts < ?5
			GROUP BY bucket ORDER BY bucket`,
			size.Milliseconds(), deviceID, int64(sp.step/time.Second), since.Truncate(sp.step).UnixMilli(), sp.cut.UnixMilli())
		if err != nil {
			return nil, err
		}
	}
	raw, err := s.rttBuckets(ctx, `
		SELECT ts / ?1 * ?1 AS bucket, COUNT(*), COUNT(rtt_ms), COALESCE(AVG(rtt_ms), 0)
		FROM pings WHERE `+numbered+` AND ts >= ?3
		GROUP BY bucket ORDER BY bucket`,
		size.Milliseconds(), deviceID, sp.cut.UnixMilli())
	if err != nil {
		return nil, err
	}
	return append(out, raw...), nil
}

// rttBuckets runs a query for buckets: each has its start, how many pings it
// has, how many got a reply and their average in milliseconds.
func (s *Store) rttBuckets(ctx context.Context, query string, args ...any) ([]RTTBucket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read the round-trip history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []RTTBucket
	for rows.Next() {
		var (
			start int64
			b     RTTBucket
			avgMS float64
		)
		if err := rows.Scan(&start, &b.Pings, &b.Replies, &avgMS); err != nil {
			return nil, fmt.Errorf("read the round-trip history: %w", err)
		}
		b.Start = time.UnixMilli(start)
		b.RTT = time.Duration(avgMS * float64(time.Millisecond))
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the round-trip history: %w", err)
	}
	return out, nil
}

// ms returns d in milliseconds, with fractions.
func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}
