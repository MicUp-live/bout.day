CREATE TABLE IF NOT EXISTS bout_clock_snapshots (
  bout_id TEXT NOT NULL,
  snapshot_seq BIGINT NOT NULL,
  clocks_json TEXT NOT NULL,
  jam_state_json TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (bout_id, snapshot_seq)
)
