CREATE INDEX ASYNC IF NOT EXISTS idx_webauthn_challenges_expires ON webauthn_challenges (expires_at);
