CREATE TABLE IF NOT EXISTS bout_events (
  bout_id TEXT NOT NULL,
  created_at_ms BIGINT NOT NULL,
  event_id TEXT NOT NULL,
  actor_name TEXT NOT NULL,
  actor_role TEXT NOT NULL,
  event_type TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  PRIMARY KEY (bout_id, created_at_ms, event_id)
)
