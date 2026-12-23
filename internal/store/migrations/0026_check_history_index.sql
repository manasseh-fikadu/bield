-- A check's history needs only these columns, so with all of them in the index
-- it's read from there, without looking up each result in the table.
DROP INDEX check_results_check_ts;
CREATE INDEX check_results_check_ts ON check_results (check_id, ts, ok, latency_ms);
