-- Missed ping alerts per device (#140): whether to alert when the device is
-- online but stops answering Bield's pings. 0 or 1, or NULL for the default,
-- which is off for phones and tablets.
ALTER TABLE device_settings ADD COLUMN alert_pings INTEGER;
