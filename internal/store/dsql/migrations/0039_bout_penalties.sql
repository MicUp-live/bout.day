CREATE TABLE IF NOT EXISTS bout_penalties (
  bout_id TEXT NOT NULL,
  team_id TEXT NOT NULL,
  penalty_id INT NOT NULL,
  skater_id TEXT NOT NULL,
  code TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  role TEXT NOT NULL,
  captain_served BOOLEAN NOT NULL DEFAULT FALSE,
  box_trip_id TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (bout_id, team_id, penalty_id)
)
