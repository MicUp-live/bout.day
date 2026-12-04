CREATE TABLE IF NOT EXISTS bout_teams (
  bout_id TEXT NOT NULL,
  team_id TEXT NOT NULL,
  side TEXT NOT NULL,
  timeouts_left INT NOT NULL DEFAULT 3,
  reviews_left INT NOT NULL DEFAULT 1,
  PRIMARY KEY (bout_id, team_id)
)
