CREATE TABLE IF NOT EXISTS bout_skaters (
  bout_id TEXT NOT NULL,
  team_id TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  skater_number TEXT NOT NULL,
  skater_name TEXT NOT NULL DEFAULT '',
  is_captain BOOLEAN NOT NULL DEFAULT FALSE,
  is_alternate BOOLEAN NOT NULL DEFAULT FALSE,
  fouled_out BOOLEAN NOT NULL DEFAULT FALSE,
  expelled BOOLEAN NOT NULL DEFAULT FALSE,
  safety_removed BOOLEAN NOT NULL DEFAULT FALSE,
  injury_sit_out INT NOT NULL DEFAULT 0,
  period_injuries INT NOT NULL DEFAULT 0,
  removed_period INT NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, team_id, skater_id)
)
