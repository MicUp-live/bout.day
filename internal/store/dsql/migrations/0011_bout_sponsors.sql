CREATE TABLE IF NOT EXISTS bout_sponsors (
  scope_id TEXT NOT NULL,
  sponsor_id TEXT NOT NULL,
  sort_order INT NOT NULL DEFAULT 0,
  PRIMARY KEY (scope_id, sponsor_id)
)
