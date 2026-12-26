-- How hot each device's temperature sensors were, and how fast its fans turned.
-- The rows are kept and summed up as those of metrics are. device_id is as in
-- metrics, and sensor is the name of the sensor or the fan.

CREATE TABLE sensor_metrics (
    ts        INTEGER NOT NULL, -- Unix milliseconds
    device_id TEXT NOT NULL,
    kind      TEXT NOT NULL, -- temp or fan
    sensor    TEXT NOT NULL,
    value     REAL NOT NULL -- degrees Celsius, or turns a minute
) STRICT;

CREATE INDEX sensor_metrics_device_ts ON sensor_metrics (device_id, ts);
CREATE INDEX sensor_metrics_ts ON sensor_metrics (ts);

-- step, ts and n are as in metrics_rollup.
CREATE TABLE sensor_metrics_rollup (
    device_id TEXT    NOT NULL,
    step      INTEGER NOT NULL,
    ts        INTEGER NOT NULL,
    kind      TEXT    NOT NULL,
    sensor    TEXT    NOT NULL,
    n         INTEGER NOT NULL,
    value     REAL    NOT NULL,
    PRIMARY KEY (device_id, step, ts, kind, sensor)
) STRICT, WITHOUT ROWID;

CREATE INDEX sensor_metrics_rollup_step_ts ON sensor_metrics_rollup (step, ts);
