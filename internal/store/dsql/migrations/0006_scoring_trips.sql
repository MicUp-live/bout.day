CREATE TABLE IF NOT EXISTS scoring_trips (
  bout_id TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  team_id TEXT NOT NULL,
  trip_no INT NOT NULL,
  points INT NOT NULL DEFAULT 0,
  after_sp BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (bout_id, period_no, jam_no, team_id, trip_no)
)
