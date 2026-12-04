CREATE TABLE IF NOT EXISTS bout_sponsors (
  bout_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  sponsor_id TEXT NOT NULL,
  sort_order INT NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, sponsor_id)
)
