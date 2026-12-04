CREATE TABLE IF NOT EXISTS timeouts (
  bout_id TEXT NOT NULL,
  timeout_id TEXT NOT NULL,
  period_no INT NOT NULL,
  jam_no INT NOT NULL,
  owner_type TEXT NOT NULL,
  is_review BOOLEAN NOT NULL DEFAULT FALSE,
  review_retained BOOLEAN NOT NULL DEFAULT FALSE,
  PRIMARY KEY (bout_id, timeout_id)
)
