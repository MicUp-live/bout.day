CREATE INDEX ASYNC IF NOT EXISTS idx_command_idempotency_keys_expires_at ON command_idempotency_keys (expires_at)
