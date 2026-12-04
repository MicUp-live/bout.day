CREATE TABLE IF NOT EXISTS bout_role_locks (
  bout_id TEXT NOT NULL,
  role TEXT NOT NULL,
  device_id TEXT NOT NULL,
  official_name TEXT NOT NULL,
  status TEXT NOT NULL,
  lease_epoch BIGINT NOT NULL DEFAULT 1,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (bout_id, role, device_id)
)
