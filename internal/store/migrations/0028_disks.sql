-- How full each of a device's disks was, besides the one that holds / (or the
-- Windows system drive), which is in metrics. The rows are kept and summed up
-- as those of metrics are. device_id is as in metrics, and mount is where the
-- disk is mounted, such as /data or D:.

CREATE TABLE disk_metrics (
    ts        INTEGER NOT NULL, -- Unix milliseconds
    device_id TEXT NOT NULL,
    mount     TEXT NOT NULL,
    used      REAL NOT NULL -- percent
) STRICT;

CREATE INDEX disk_metrics_device_ts ON disk_metrics (device_id, ts);
CREATE INDEX disk_metrics_ts ON disk_metrics (ts);

-- step, ts and n are as in metrics_rollup.
CREATE TABLE disk_metrics_rollup (
    device_id TEXT    NOT NULL,
    step      INTEGER NOT NULL,
    ts        INTEGER NOT NULL,
    mount     TEXT    NOT NULL,
    n         INTEGER NOT NULL,
    used      REAL    NOT NULL,
    PRIMARY KEY (device_id, step, ts, mount)
) STRICT, WITHOUT ROWID;

CREATE INDEX disk_metrics_rollup_step_ts ON disk_metrics_rollup (step, ts);
