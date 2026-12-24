-- Extra ports where a machine's agent looks for model runners (#226), such as
-- "9000,9001", or "" for none.
ALTER TABLE device_settings ADD COLUMN runner_ports TEXT NOT NULL DEFAULT '';
