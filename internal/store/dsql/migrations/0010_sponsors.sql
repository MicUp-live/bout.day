CREATE TABLE IF NOT EXISTS sponsors (
  league_id TEXT NOT NULL,
  sponsor_id TEXT NOT NULL,
  name TEXT NOT NULL,
  tier TEXT NOT NULL,
  asset_key TEXT NOT NULL,
  click_url TEXT,
  display_ms INT NOT NULL DEFAULT 10000,
  active BOOLEAN NOT NULL DEFAULT TRUE,
  PRIMARY KEY (league_id, sponsor_id)
)
