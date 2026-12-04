CREATE TABLE IF NOT EXISTS bout_clocks (
  bout_id TEXT NOT NULL,
  clock_type TEXT NOT NULL,
  running BOOLEAN NOT NULL DEFAULT FALSE,
  base_ms BIGINT NOT NULL DEFAULT 0,
  started_at_server_ms BIGINT NOT NULL DEFAULT 0,
  max_ms BIGINT NOT NULL DEFAULT 0,
  count_down BOOLEAN NOT NULL DEFAULT TRUE,
  PRIMARY KEY (bout_id, clock_type)
)
