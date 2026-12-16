package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// VNCPassword is the password of the VNC server on a Windows machine, which
// Bield signs in to it with. API answers never carry Password.
type VNCPassword struct {
	DeviceID string
	Password string
	// SetAt is when it was saved, and SetBy the login of the admin who did.
	SetAt time.Time
	SetBy string
}

// VNCPassword returns the VNC password saved for a machine, if any.
func (s *Store) VNCPassword(ctx context.Context, deviceID string) (VNCPassword, bool, error) {
	v := VNCPassword{DeviceID: deviceID}
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT password, set_at, set_by FROM vnc_passwords WHERE device_id = ?", deviceID).
		Scan(&v.Password, &at, &v.SetBy)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return VNCPassword{}, false, nil
	case err != nil:
		return VNCPassword{}, false, fmt.Errorf("read a VNC password: %w", err)
	}
	v.SetAt = time.UnixMilli(at)
	return v, true, nil
}

// SetVNCPassword saves a machine's VNC password, in place of the one saved
// for it, if any.
func (s *Store) SetVNCPassword(ctx context.Context, v VNCPassword) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO vnc_passwords (device_id, password, set_at, set_by) VALUES (?, ?, ?, ?)
		ON CONFLICT (device_id) DO UPDATE SET password = excluded.password, set_at = excluded.set_at, set_by = excluded.set_by`,
		v.DeviceID, v.Password, v.SetAt.UnixMilli(), v.SetBy)
	if err != nil {
		return fmt.Errorf("save a VNC password: %w", err)
	}
	return nil
}

// DeleteVNCPassword forgets a machine's VNC password, and reports whether
// one was saved.
func (s *Store) DeleteVNCPassword(ctx context.Context, deviceID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM vnc_passwords WHERE device_id = ?", deviceID)
	if err != nil {
		return false, fmt.Errorf("forget a VNC password: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("forget a VNC password: %w", err)
	}
	return n > 0, nil
}
