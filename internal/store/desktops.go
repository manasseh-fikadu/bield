package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Desktop says an admin let Bield open a machine's screen.
type Desktop struct {
	// DeviceID is the ID its SSH access is kept under: the device's ID, or
	// HubID for the machine Bield runs on.
	DeviceID  string
	EnabledAt time.Time
	// EnabledBy is the login of the admin who turned it on.
	EnabledBy string
}

// Desktop returns whether a machine's desktop is turned on, and since when.
func (s *Store) Desktop(ctx context.Context, deviceID string) (Desktop, bool, error) {
	d := Desktop{DeviceID: deviceID}
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT enabled_at, enabled_by FROM desktops WHERE device_id = ?", deviceID).
		Scan(&at, &d.EnabledBy)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Desktop{}, false, nil
	case err != nil:
		return Desktop{}, false, fmt.Errorf("read whether a desktop is turned on: %w", err)
	}
	d.EnabledAt = time.UnixMilli(at)
	return d, true, nil
}

// SetDesktop turns a machine's desktop on, as the admin with login by, or
// off. Turning on one that's on already keeps who did it first. It reports
// whether that changed anything.
func (s *Store) SetDesktop(ctx context.Context, deviceID string, on bool, by string) (bool, error) {
	var (
		res sql.Result
		err error
	)
	if on {
		res, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO desktops (device_id, enabled_at, enabled_by) VALUES (?, ?, ?)",
			deviceID, time.Now().UnixMilli(), by)
	} else {
		res, err = s.db.ExecContext(ctx, "DELETE FROM desktops WHERE device_id = ?", deviceID)
	}
	if err != nil {
		return false, fmt.Errorf("turn a desktop on or off: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("turn a desktop on or off: %w", err)
	}
	return n > 0, nil
}
