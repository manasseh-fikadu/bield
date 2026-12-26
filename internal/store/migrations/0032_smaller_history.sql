-- Makes the history of disks, drives, sensors and GPUs about a quarter of its
-- size. Each row had the device's ID and the name of the disk or sensor in full,
-- and the device's ID was in two more places for the indexes. Now both are
-- numbers, and the rows are kept in the order that they're read in, so they need
-- no other index.

-- The devices that have such history. device_id is as in metrics. used_at is
-- when it last got some, to the day, in Unix milliseconds.
CREATE TABLE history_devices (
    id        INTEGER PRIMARY KEY,
    device_id TEXT    NOT NULL UNIQUE,
    used_at   INTEGER NOT NULL
) STRICT;

-- The names in such history, which devices share. kind is disk for a mount
-- point, drive, temp or fan for a sensor, or gpu.
CREATE TABLE history_names (
    id      INTEGER PRIMARY KEY,
    kind    TEXT    NOT NULL,
    name    TEXT    NOT NULL,
    used_at INTEGER NOT NULL,
    UNIQUE (kind, name)
) STRICT;

INSERT INTO history_devices (device_id, used_at)
SELECT device_id, MAX(ts) FROM (
    SELECT device_id, ts FROM disk_metrics UNION ALL SELECT device_id, ts FROM disk_metrics_rollup
    UNION ALL SELECT device_id, ts FROM drive_metrics UNION ALL SELECT device_id, ts FROM drive_metrics_rollup
    UNION ALL SELECT device_id, ts FROM sensor_metrics UNION ALL SELECT device_id, ts FROM sensor_metrics_rollup
    UNION ALL SELECT device_id, ts FROM gpu_metrics UNION ALL SELECT device_id, ts FROM gpu_metrics_rollup
) GROUP BY device_id;

INSERT INTO history_names (kind, name, used_at)
SELECT kind, name, MAX(ts) FROM (
    SELECT 'disk' AS kind, mount AS name, ts FROM disk_metrics UNION ALL SELECT 'disk', mount, ts FROM disk_metrics_rollup
    UNION ALL SELECT 'drive', drive, ts FROM drive_metrics UNION ALL SELECT 'drive', drive, ts FROM drive_metrics_rollup
    UNION ALL SELECT kind, sensor, ts FROM sensor_metrics UNION ALL SELECT kind, sensor, ts FROM sensor_metrics_rollup
    UNION ALL SELECT 'gpu', gpu, ts FROM gpu_metrics UNION ALL SELECT 'gpu', gpu, ts FROM gpu_metrics_rollup
) GROUP BY kind, name;

-- In all of these, device is a row of history_devices, and mount, drive, sensor
-- and gpu are rows of history_names. The rest is as it was.

ALTER TABLE disk_metrics RENAME TO old_disk_metrics;
CREATE TABLE disk_metrics (
    device INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    mount  INTEGER NOT NULL,
    used   REAL    NOT NULL,
    PRIMARY KEY (device, ts, mount)
) STRICT, WITHOUT ROWID;
INSERT OR REPLACE INTO disk_metrics
SELECT d.id, o.ts, n.id, o.used FROM old_disk_metrics o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'disk' AND n.name = o.mount;
DROP TABLE old_disk_metrics;

ALTER TABLE disk_metrics_rollup RENAME TO old_disk_metrics_rollup;
CREATE TABLE disk_metrics_rollup (
    device INTEGER NOT NULL,
    step   INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    mount  INTEGER NOT NULL,
    n      INTEGER NOT NULL,
    used   REAL    NOT NULL,
    PRIMARY KEY (device, step, ts, mount)
) STRICT, WITHOUT ROWID;
INSERT INTO disk_metrics_rollup
SELECT d.id, o.step, o.ts, n.id, o.n, o.used FROM old_disk_metrics_rollup o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'disk' AND n.name = o.mount;
DROP TABLE old_disk_metrics_rollup;

ALTER TABLE drive_metrics RENAME TO old_drive_metrics;
CREATE TABLE drive_metrics (
    device INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    drive  INTEGER NOT NULL,
    read   REAL    NOT NULL,
    write  REAL    NOT NULL,
    PRIMARY KEY (device, ts, drive)
) STRICT, WITHOUT ROWID;
INSERT OR REPLACE INTO drive_metrics
SELECT d.id, o.ts, n.id, o.read, o.write FROM old_drive_metrics o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'drive' AND n.name = o.drive;
DROP TABLE old_drive_metrics;

ALTER TABLE drive_metrics_rollup RENAME TO old_drive_metrics_rollup;
CREATE TABLE drive_metrics_rollup (
    device INTEGER NOT NULL,
    step   INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    drive  INTEGER NOT NULL,
    n      INTEGER NOT NULL,
    read   REAL    NOT NULL,
    write  REAL    NOT NULL,
    PRIMARY KEY (device, step, ts, drive)
) STRICT, WITHOUT ROWID;
INSERT INTO drive_metrics_rollup
SELECT d.id, o.step, o.ts, n.id, o.n, o.read, o.write FROM old_drive_metrics_rollup o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'drive' AND n.name = o.drive;
DROP TABLE old_drive_metrics_rollup;

ALTER TABLE sensor_metrics RENAME TO old_sensor_metrics;
CREATE TABLE sensor_metrics (
    device INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    sensor INTEGER NOT NULL,
    value  REAL    NOT NULL,
    PRIMARY KEY (device, ts, sensor)
) STRICT, WITHOUT ROWID;
INSERT OR REPLACE INTO sensor_metrics
SELECT d.id, o.ts, n.id, o.value FROM old_sensor_metrics o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = o.kind AND n.name = o.sensor;
DROP TABLE old_sensor_metrics;

ALTER TABLE sensor_metrics_rollup RENAME TO old_sensor_metrics_rollup;
CREATE TABLE sensor_metrics_rollup (
    device INTEGER NOT NULL,
    step   INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    sensor INTEGER NOT NULL,
    n      INTEGER NOT NULL,
    value  REAL    NOT NULL,
    PRIMARY KEY (device, step, ts, sensor)
) STRICT, WITHOUT ROWID;
INSERT INTO sensor_metrics_rollup
SELECT d.id, o.step, o.ts, n.id, o.n, o.value FROM old_sensor_metrics_rollup o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = o.kind AND n.name = o.sensor;
DROP TABLE old_sensor_metrics_rollup;

ALTER TABLE gpu_metrics RENAME TO old_gpu_metrics;
CREATE TABLE gpu_metrics (
    device INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    gpu    INTEGER NOT NULL,
    usage  REAL,
    mem    REAL,
    power  REAL,
    temp   REAL,
    PRIMARY KEY (device, ts, gpu)
) STRICT, WITHOUT ROWID;
INSERT OR REPLACE INTO gpu_metrics
SELECT d.id, o.ts, n.id, o.usage, o.mem, o.power, o.temp FROM old_gpu_metrics o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'gpu' AND n.name = o.gpu;
DROP TABLE old_gpu_metrics;

ALTER TABLE gpu_metrics_rollup RENAME TO old_gpu_metrics_rollup;
CREATE TABLE gpu_metrics_rollup (
    device  INTEGER NOT NULL,
    step    INTEGER NOT NULL,
    ts      INTEGER NOT NULL,
    gpu     INTEGER NOT NULL,
    usage   REAL,
    usage_n INTEGER NOT NULL,
    mem     REAL,
    mem_n   INTEGER NOT NULL,
    power   REAL,
    power_n INTEGER NOT NULL,
    temp    REAL,
    temp_n  INTEGER NOT NULL,
    PRIMARY KEY (device, step, ts, gpu)
) STRICT, WITHOUT ROWID;
INSERT INTO gpu_metrics_rollup
SELECT d.id, o.step, o.ts, n.id, o.usage, o.usage_n, o.mem, o.mem_n, o.power, o.power_n, o.temp, o.temp_n FROM old_gpu_metrics_rollup o
JOIN history_devices d ON d.device_id = o.device_id JOIN history_names n ON n.kind = 'gpu' AND n.name = o.gpu;
DROP TABLE old_gpu_metrics_rollup;
