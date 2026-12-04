-- A new table name, not a drop-and-recreate of bout_idempotency_keys, so rerunning migrations can never wipe live keys.
CREATE TABLE IF NOT EXISTS command_idempotency_keys (
  bout_id TEXT NOT NULL,
  actor_role TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  seq BIGINT NOT NULL,
  response_json TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (bout_id, actor_role, idempotency_key)
)
