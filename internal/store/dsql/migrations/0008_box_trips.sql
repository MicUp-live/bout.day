CREATE TABLE IF NOT EXISTS box_trips (
  bout_id TEXT NOT NULL,
  box_trip_id TEXT NOT NULL,
  team_id TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  is_current BOOLEAN NOT NULL DEFAULT TRUE,
  clock_running BOOLEAN NOT NULL DEFAULT FALSE,
  base_ms BIGINT NOT NULL DEFAULT 30000,
  started_at_server_ms BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, box_trip_id)
)
