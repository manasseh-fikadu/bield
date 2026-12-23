-- Deleting expired history looks at a span of time and not at a device, a
-- container or a check. Without these, it read each of these tables whole
-- while it kept every other write waiting.
CREATE INDEX usage_samples_ts ON usage_samples (ts);
CREATE INDEX container_metrics_ts ON container_metrics (ts);
CREATE INDEX check_results_ts ON check_results (ts);

-- The samples that still have to lose their detail, as in package store's
-- prune.go. SQLite uses this only for a query with these same conditions.
CREATE INDEX usage_samples_detail_ts ON usage_samples (ts)
    WHERE detail IS NOT NULL AND ts / 60000 % 10 != 0;
