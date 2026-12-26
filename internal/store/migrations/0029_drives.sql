-- What each device read from and wrote to its physical drives. The rows are
-- kept and summed up as those of metrics are. device_id is as in metrics, and
-- drive is the system's name for it, such as nvme0n1, disk0 or C:.

CREATE TABLE drive_metrics (
    ts        INTEGER NOT NULL, -- Unix milliseconds
    device_id TEXT NOT NULL,
    drive     TEXT NOT NULL,
    read      REAL NOT NULL, -- bytes per second
    write     REAL NOT NULL
) STRICT;

CREATE INDEX drive_metrics_device_ts ON drive_metrics (device_id, ts);
CREATE INDEX drive_metrics_ts ON drive_metrics (ts);

-- step, ts and n are as in metrics_rollup.
CREATE TABLE drive_metrics_rollup (
    device_id TEXT    NOT NULL,
    step      INTEGER NOT NULL,
    ts        INTEGER NOT NULL,
    drive     TEXT    NOT NULL,
    n         INTEGER NOT NULL,
    read      REAL    NOT NULL,
    write     REAL    NOT NULL,
    PRIMARY KEY (device_id, step, ts, drive)
) STRICT, WITHOUT ROWID;

CREATE INDEX drive_metrics_rollup_step_ts ON drive_metrics_rollup (step, ts);
