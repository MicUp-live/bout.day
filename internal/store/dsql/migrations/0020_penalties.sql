CREATE TABLE IF NOT EXISTS penalties (
  bout_id TEXT NOT NULL,
  penalty_id TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  team_id TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  code TEXT NOT NULL,
  served BOOLEAN NOT NULL DEFAULT FALSE,
  fo_exp BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (bout_id, penalty_id)
)
