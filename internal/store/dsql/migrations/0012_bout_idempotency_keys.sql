-- Idempotency-Key replay store for POST /api/bouts/:id/commands, keyed by bout_id so it never contends across bouts.
CREATE TABLE IF NOT EXISTS bout_idempotency_keys (
  bout_id TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  seq BIGINT NOT NULL,
  response_json TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (bout_id, idempotency_key)
)
