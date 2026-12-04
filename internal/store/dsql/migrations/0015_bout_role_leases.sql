CREATE TABLE IF NOT EXISTS bout_role_leases (
  bout_id TEXT NOT NULL,
  role TEXT NOT NULL,
  active_device_id TEXT,
  lease_epoch BIGINT NOT NULL DEFAULT 1,
  PRIMARY KEY (bout_id, role)
)
