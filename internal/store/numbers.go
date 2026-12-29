package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// The history of metrics, round-trip times, disks, drives, sensors and GPUs has
// a row for each of them once or twice a minute, so its rows have numbers in
// place of the device's ID and the name of the disk or sensor: those of the
// rows in history_devices and history_names.

// The kinds of names in history_names, besides those of sensors, which are
// their SensorKind.
const (
	kindDisk  = "disk"
	kindDrive = "drive"
	kindGPU   = "gpu"
)

const (
	// numbered is a condition for the rows of the device whose ID is ?2.
	numbered = "device = (SELECT id FROM history_devices WHERE device_id = ?2)"
	// everyDevice is a condition that all rows meet. It's for finding rows by
	// their time, which their tables only have an order for within a device.
	everyDevice = "device IN (SELECT id FROM history_devices)"

	// usedEvery is how old used_at gets before it's written again, and
	// numbersKeep how much longer than the history the numbers are kept, so
	// that no row is left without its name.
	usedEvery   = 24 * time.Hour
	numbersKeep = 2 * usedEvery
)

// expireNumbers returns the query that deletes the rows of history_devices or
// history_names that were last used before its one parameter. It deletes none
// while there is history from that long ago, such as when deleting that failed:
// a row without its device would never be found again.
func expireNumbers(table string) string {
	// Rows can be up to usedEvery newer than used_at says.
	old := " AND ts < ?1 + " + strconv.FormatInt(usedEvery.Milliseconds(), 10) + ")"
	var query strings.Builder
	query.WriteString("DELETE FROM " + table + " WHERE used_at < ?1")
	for _, sr := range allSeries {
		query.WriteString(" AND NOT EXISTS (SELECT 1 FROM " + sr.raw + " WHERE " + everyDevice + old +
			" AND NOT EXISTS (SELECT 1 FROM " + sr.rollup + " WHERE " + everyDevice + " AND step IN (" + fineS + ", " + coarseS + ")" + old)
	}
	return query.String()
}

// A number is the row of a device or a name.
type number struct {
	id     int64
	usedAt int64
}

// numbers finds the numbers of devices and names in a transaction, and gives
// new ones to those that have none.
type numbers struct {
	tx      *sql.Tx
	devices map[string]number
	names   map[[2]string]number
}

func newNumbers(tx *sql.Tx) *numbers {
	return &numbers{tx: tx, devices: map[string]number{}, names: map[[2]string]number{}}
}

// device returns the number of a device that has history at a time.
func (n *numbers) device(ctx context.Context, deviceID string, at time.Time) (int64, error) {
	got, err := n.find(ctx, n.devices[deviceID], at,
		"SELECT id, used_at FROM history_devices WHERE device_id = ?",
		`INSERT INTO history_devices (used_at, device_id) VALUES (?, ?)
			ON CONFLICT (device_id) DO UPDATE SET used_at = excluded.used_at RETURNING id`, deviceID)
	n.devices[deviceID] = got
	return got.id, err
}

// name returns the number of the name of a disk, drive, sensor or GPU that has
// history at a time.
func (n *numbers) name(ctx context.Context, kind, name string, at time.Time) (int64, error) {
	key := [2]string{kind, name}
	got, err := n.find(ctx, n.names[key], at,
		"SELECT id, used_at FROM history_names WHERE kind = ? AND name = ?",
		`INSERT INTO history_names (used_at, kind, name) VALUES (?, ?, ?)
			ON CONFLICT (kind, name) DO UPDATE SET used_at = excluded.used_at RETURNING id`, kind, name)
	n.names[key] = got
	return got.id, err
}

// find returns the number that query finds with args, unless it's known, and
// writes when it was used with upsert if it has none or that's long ago.
func (n *numbers) find(ctx context.Context, known number, at time.Time, query, upsert string, args ...any) (number, error) {
	ts := at.UnixMilli()
	if known.id == 0 {
		err := n.tx.QueryRowContext(ctx, query, args...).Scan(&known.id, &known.usedAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return number{}, err
		}
	}
	if known.id != 0 && ts < known.usedAt+usedEvery.Milliseconds() {
		return known, nil
	}
	known.usedAt = ts
	err := n.tx.QueryRowContext(ctx, upsert, append([]any{ts}, args...)...).Scan(&known.id)
	return known, err
}
