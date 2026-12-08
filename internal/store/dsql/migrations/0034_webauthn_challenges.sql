CREATE TABLE IF NOT EXISTS webauthn_challenges (
    challenge_id TEXT PRIMARY KEY,
    purpose TEXT NOT NULL,
    user_id TEXT NOT NULL DEFAULT '',
    session_json TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
