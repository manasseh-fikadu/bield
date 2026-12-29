-- The port of a machine's node_exporter that Bield reads its metrics from
-- (#310), or 0 for not reading any.
ALTER TABLE device_settings ADD COLUMN exporter_port INTEGER NOT NULL DEFAULT 0;
