CREATE TABLE IF NOT EXISTS statsbook_exports (
  bout_id TEXT PRIMARY KEY,
  status TEXT NOT NULL,
  s3_key TEXT,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)
