CREATE TABLE IF NOT EXISTS jams (
  bout_id TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  call_off BOOLEAN NOT NULL DEFAULT FALSE,
  injury_continuation BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (bout_id, period_no, jam_no)
)
