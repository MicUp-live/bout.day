CREATE TABLE IF NOT EXISTS bouts (
  bout_id TEXT PRIMARY KEY,
  short_code TEXT NOT NULL,
  tournament_id TEXT,
  league_id TEXT NOT NULL,
  sanctioning_body TEXT NOT NULL DEFAULT '',
  ruleset_id TEXT NOT NULL DEFAULT 'standard-flat-track',
  ruleset_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'scheduled',
  current_period INT NOT NULL DEFAULT 0,
  current_jam INT NOT NULL DEFAULT 0,
  in_jam BOOLEAN NOT NULL DEFAULT FALSE,
  in_overtime BOOLEAN NOT NULL DEFAULT FALSE,
  in_sudden_score BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)
