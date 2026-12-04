CREATE TABLE IF NOT EXISTS bout_events (
  bout_id TEXT NOT NULL,
  seq BIGINT NOT NULL,
  actor_name TEXT NOT NULL,
  actor_role TEXT NOT NULL,
  event_type TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (bout_id, seq)
)
