-- What each device's GPUs did. The rows are kept and summed up as those of
-- metrics are. device_id is as in metrics, and gpu is the GPU's name. A column
-- is null if the GPU doesn't say.

CREATE TABLE gpu_metrics (
    ts        INTEGER NOT NULL, -- Unix milliseconds
    device_id TEXT NOT NULL,
    gpu       TEXT NOT NULL,
    usage     REAL, -- percent of the time
    mem       REAL, -- percent of its own memory
    power     REAL, -- watts
    temp      REAL -- degrees Celsius
) STRICT;

CREATE INDEX gpu_metrics_device_ts ON gpu_metrics (device_id, ts);
CREATE INDEX gpu_metrics_ts ON gpu_metrics (ts);

-- step, ts and n are as in metrics_rollup.
CREATE TABLE gpu_metrics_rollup (
    device_id TEXT    NOT NULL,
    step      INTEGER NOT NULL,
    ts        INTEGER NOT NULL,
    gpu       TEXT    NOT NULL,
    n         INTEGER NOT NULL,
    usage     REAL,
    mem       REAL,
    power     REAL,
    temp      REAL,
    PRIMARY KEY (device_id, step, ts, gpu)
) STRICT, WITHOUT ROWID;

CREATE INDEX gpu_metrics_rollup_step_ts ON gpu_metrics_rollup (step, ts);
