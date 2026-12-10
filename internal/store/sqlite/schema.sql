CREATE TABLE IF NOT EXISTS users (
  user_id TEXT PRIMARY KEY,
  email TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON users (email);

CREATE TABLE IF NOT EXISTS teams (
  team_id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL,
  name TEXT NOT NULL,
  color_hex TEXT NOT NULL DEFAULT '#1E293B'
);
CREATE INDEX IF NOT EXISTS idx_teams_owner_id ON teams (owner_id);

CREATE TABLE IF NOT EXISTS skaters (
  skater_id TEXT PRIMARY KEY,
  team_id TEXT NOT NULL,
  number TEXT NOT NULL,
  name TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_skaters_team_id ON skaters (team_id);

CREATE TABLE IF NOT EXISTS bouts (
  bout_id TEXT PRIMARY KEY,
  short_code TEXT NOT NULL,
  join_pin TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  home_team_id TEXT NOT NULL,
  away_team_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  venue TEXT NOT NULL DEFAULT '',
  event_date TEXT,
  sanctioning_body TEXT NOT NULL DEFAULT '',
  ruleset_id TEXT NOT NULL DEFAULT 'standard-flat-track',
  ruleset_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'scheduled',
  current_period INTEGER NOT NULL DEFAULT 0,
  current_jam INTEGER NOT NULL DEFAULT 0,
  in_jam INTEGER NOT NULL DEFAULT 0,
  in_overtime INTEGER NOT NULL DEFAULT 0,
  in_sudden_score INTEGER NOT NULL DEFAULT 0,
  last_snapshot_seq INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bouts_short_code ON bouts (short_code);
CREATE INDEX IF NOT EXISTS idx_bouts_owner_id ON bouts (owner_id);

CREATE TABLE IF NOT EXISTS bout_teams (
  bout_id TEXT NOT NULL,
  team_id TEXT NOT NULL,
  side TEXT NOT NULL,
  timeouts_left INTEGER NOT NULL DEFAULT 3,
  reviews_left INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (bout_id, team_id)
);

CREATE TABLE IF NOT EXISTS jams (
  bout_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  call_off INTEGER NOT NULL DEFAULT 0,
  injury_continuation INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, period_no, jam_no)
);

CREATE TABLE IF NOT EXISTS jam_teams (
  bout_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  team_id TEXT NOT NULL,
  lead INTEGER NOT NULL DEFAULT 0,
  lost_lead INTEGER NOT NULL DEFAULT 0,
  star_pass INTEGER NOT NULL DEFAULT 0,
  call_off INTEGER NOT NULL DEFAULT 0,
  injury INTEGER NOT NULL DEFAULT 0,
  no_initial INTEGER NOT NULL DEFAULT 0,
  jam_points INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, period_no, jam_no, team_id)
);

CREATE TABLE IF NOT EXISTS bout_clocks (
  bout_id TEXT NOT NULL,
  clock_type TEXT NOT NULL,
  running INTEGER NOT NULL DEFAULT 0,
  base_ms INTEGER NOT NULL DEFAULT 0,
  started_at_server_ms INTEGER NOT NULL DEFAULT 0,
  max_ms INTEGER NOT NULL DEFAULT 0,
  count_down INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (bout_id, clock_type)
);

CREATE TABLE IF NOT EXISTS bout_clock_snapshots (
  bout_id TEXT NOT NULL,
  snapshot_seq INTEGER NOT NULL,
  clocks_json TEXT NOT NULL,
  jam_state_json TEXT NOT NULL,
  engine_json TEXT NOT NULL,
  at_ms INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  PRIMARY KEY (bout_id, snapshot_seq)
);

CREATE TABLE IF NOT EXISTS bout_role_leases (
  bout_id TEXT NOT NULL,
  role TEXT NOT NULL,
  active_device_id TEXT,
  lease_epoch INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (bout_id, role)
);

CREATE TABLE IF NOT EXISTS bout_role_locks (
  bout_id TEXT NOT NULL,
  request_id TEXT NOT NULL,
  claim_secret_hash TEXT NOT NULL,
  role TEXT NOT NULL,
  device_id TEXT NOT NULL,
  official_name TEXT NOT NULL,
  status TEXT NOT NULL,
  lease_epoch INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (bout_id, request_id)
);
CREATE INDEX IF NOT EXISTS idx_role_locks_status ON bout_role_locks (bout_id, status);

CREATE TABLE IF NOT EXISTS scoring_trips (
  bout_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  team_id TEXT NOT NULL,
  trip_no INTEGER NOT NULL,
  points INTEGER NOT NULL DEFAULT 0,
  after_sp INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, period_no, jam_no, team_id, trip_no)
);

CREATE TABLE IF NOT EXISTS fieldings (
  bout_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  team_id TEXT NOT NULL,
  position TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  not_on_track INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, period_no, jam_no, team_id, position)
);

CREATE TABLE IF NOT EXISTS penalties (
  bout_id TEXT NOT NULL,
  penalty_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  team_id TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  code TEXT NOT NULL,
  served INTEGER NOT NULL DEFAULT 0,
  fo_exp INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, penalty_id)
);

CREATE TABLE IF NOT EXISTS timeouts (
  bout_id TEXT NOT NULL,
  timeout_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  jam_no INTEGER NOT NULL,
  owner_type TEXT NOT NULL,
  is_review INTEGER NOT NULL DEFAULT 0,
  review_retained INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, timeout_id)
);

CREATE TABLE IF NOT EXISTS box_trips (
  bout_id TEXT NOT NULL,
  box_trip_id TEXT NOT NULL,
  period_no INTEGER NOT NULL,
  start_jam_no INTEGER NOT NULL,
  end_jam_no INTEGER,
  team_id TEXT NOT NULL,
  skater_id TEXT NOT NULL,
  is_current INTEGER NOT NULL DEFAULT 1,
  clock_running INTEGER NOT NULL DEFAULT 0,
  base_ms INTEGER NOT NULL DEFAULT 30000,
  started_at_server_ms INTEGER NOT NULL DEFAULT 0,
  detail_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (bout_id, box_trip_id)
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
  bout_id TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  response_json TEXT NOT NULL,
  request_hash TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (bout_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS bout_events (
  bout_id TEXT NOT NULL,
  created_at_ms INTEGER NOT NULL,
  event_id TEXT NOT NULL,
  actor_name TEXT NOT NULL,
  actor_role TEXT NOT NULL,
  event_type TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  PRIMARY KEY (bout_id, created_at_ms, event_id)
);

CREATE TABLE IF NOT EXISTS sponsors (
  owner_id TEXT NOT NULL,
  sponsor_id TEXT NOT NULL,
  name TEXT NOT NULL,
  tier TEXT NOT NULL,
  asset_key TEXT NOT NULL,
  click_url TEXT,
  display_ms INTEGER NOT NULL DEFAULT 10000,
  active INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (owner_id, sponsor_id)
);

CREATE TABLE IF NOT EXISTS bout_sponsors (
  bout_id TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  sponsor_id TEXT NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bout_id, sponsor_id)
);
CREATE INDEX IF NOT EXISTS idx_bout_sponsors_sponsor ON bout_sponsors (owner_id, sponsor_id);

CREATE TABLE IF NOT EXISTS statsbook_exports (
  bout_id TEXT PRIMARY KEY,
  status TEXT NOT NULL,
  s3_key TEXT,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_statsbook_templates (
  user_id TEXT PRIMARY KEY,
  s3_key TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bout_coach_plans (
  bout_id TEXT NOT NULL,
  side TEXT NOT NULL,
  target_period INTEGER NOT NULL,
  target_jam INTEGER NOT NULL,
  jammer_id TEXT NOT NULL DEFAULT '',
  pivot_id TEXT NOT NULL DEFAULT '',
  blockers_json TEXT NOT NULL DEFAULT '[]',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (bout_id, side)
);

CREATE TABLE IF NOT EXISTS bout_co_hnsos (
  bout_id TEXT NOT NULL,
  user_id TEXT NOT NULL,
  email TEXT NOT NULL,
  added_by TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (bout_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_bout_co_hnsos_user ON bout_co_hnsos (user_id, bout_id);

CREATE TABLE IF NOT EXISTS user_passkeys (
  credential_id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  aaguid TEXT NOT NULL DEFAULT '',
  credential_json TEXT NOT NULL,
  sign_count INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  last_used_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_user_passkeys_user ON user_passkeys (user_id);

CREATE TABLE IF NOT EXISTS webauthn_challenges (
  challenge_id TEXT PRIMARY KEY,
  purpose TEXT NOT NULL,
  user_id TEXT NOT NULL DEFAULT '',
  session_json TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_webauthn_challenges_expires ON webauthn_challenges (expires_at);

CREATE TABLE IF NOT EXISTS user_recovery_codes (
  user_id TEXT NOT NULL,
  code_hash TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (user_id, code_hash)
);

CREATE TABLE IF NOT EXISTS user_keybindings (
  user_id TEXT PRIMARY KEY,
  bindings_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
