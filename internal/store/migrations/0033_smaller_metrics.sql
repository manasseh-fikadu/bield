-- Does for metrics and round-trip times what 0032_smaller_history.sql did for
-- the history of disks, drives, sensors and GPUs. Unlike those, releases have
-- these tables, so this has to keep the history that people have.

-- step: Looking up the machines
INSERT INTO history_devices (device_id, used_at)
SELECT device_id, MAX(ts) FROM (
    SELECT device_id, ts FROM pings UNION ALL SELECT device_id, ts FROM pings_rollup
    UNION ALL SELECT device_id, ts FROM metrics UNION ALL SELECT device_id, ts FROM metrics_rollup
) GROUP BY device_id
ON CONFLICT (device_id) DO UPDATE SET used_at = MAX(used_at, excluded.used_at);

-- In all of these, device is a row of history_devices, and the rest is as it
-- was. They're filled in order, which leaves no gaps in the file.

-- Until now, a device could have two samples of the same millisecond: if Bield
-- restarted right after an agent's report, it stored that report again, without
-- its network speeds. So the first of them stays.
-- step: Converting the last days of round-trip times
ALTER TABLE pings RENAME TO old_pings;
CREATE TABLE pings (
    device INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    rtt_ms REAL,
    PRIMARY KEY (device, ts)
) STRICT, WITHOUT ROWID;
INSERT INTO pings (device, ts, rtt_ms)
SELECT d.id, o.ts, o.rtt_ms
FROM history_devices d CROSS JOIN old_pings o ON o.device_id = d.device_id
ORDER BY d.id, o.ts, o.rowid
ON CONFLICT (device, ts) DO NOTHING;
DROP TABLE old_pings;

-- step: Converting older round-trip times
ALTER TABLE pings_rollup RENAME TO old_pings_rollup;
CREATE TABLE pings_rollup (
    device  INTEGER NOT NULL,
    step    INTEGER NOT NULL,
    ts      INTEGER NOT NULL,
    pings   INTEGER NOT NULL,
    replies INTEGER NOT NULL,
    rtt_ms  REAL,
    PRIMARY KEY (device, step, ts)
) STRICT, WITHOUT ROWID;
INSERT INTO pings_rollup (device, step, ts, pings, replies, rtt_ms)
SELECT d.id, o.step, o.ts, o.pings, o.replies, o.rtt_ms
FROM history_devices d CROSS JOIN old_pings_rollup o ON o.device_id = d.device_id
ORDER BY d.id, o.step, o.ts;
DROP TABLE old_pings_rollup;

-- step: Converting older metrics
ALTER TABLE metrics_rollup RENAME TO old_metrics_rollup;
CREATE TABLE metrics_rollup (
    device  INTEGER NOT NULL,
    step    INTEGER NOT NULL,
    ts      INTEGER NOT NULL,
    n       INTEGER NOT NULL,
    cpu     REAL,
    mem     REAL,
    disk    REAL,
    load1   REAL,
    net_rx  REAL,
    net_tx  REAL,
    temp    REAL,
    battery REAL,
    PRIMARY KEY (device, step, ts)
) STRICT, WITHOUT ROWID;
INSERT INTO metrics_rollup (device, step, ts, n, cpu, mem, disk, load1, net_rx, net_tx, temp, battery)
SELECT d.id, o.step, o.ts, o.n, o.cpu, o.mem, o.disk, o.load1, o.net_rx, o.net_tx, o.temp, o.battery
FROM history_devices d CROSS JOIN old_metrics_rollup o ON o.device_id = d.device_id
ORDER BY d.id, o.step, o.ts;
DROP TABLE old_metrics_rollup;

-- step: Converting the last days of metrics
ALTER TABLE metrics RENAME TO old_metrics;
CREATE TABLE metrics (
    device  INTEGER NOT NULL,
    ts      INTEGER NOT NULL,
    cpu     REAL,
    mem     REAL,
    disk    REAL,
    load1   REAL,
    net_rx  REAL,
    net_tx  REAL,
    temp    REAL,
    battery REAL,
    PRIMARY KEY (device, ts)
) STRICT, WITHOUT ROWID;
INSERT INTO metrics (device, ts, cpu, mem, disk, load1, net_rx, net_tx, temp, battery)
SELECT d.id, o.ts, o.cpu, o.mem, o.disk, o.load1, o.net_rx, o.net_tx, o.temp, o.battery
FROM history_devices d CROSS JOIN old_metrics o ON o.device_id = d.device_id
ORDER BY d.id, o.ts, o.rowid
ON CONFLICT (device, ts) DO NOTHING;
DROP TABLE old_metrics;
