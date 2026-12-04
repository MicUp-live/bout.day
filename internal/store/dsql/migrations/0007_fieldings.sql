CREATE TABLE IF NOT EXISTS fieldings (
  bout_id TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  team_id TEXT NOT NULL,
  position TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  not_on_track BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (bout_id, period_no, jam_no, team_id, position)
)
