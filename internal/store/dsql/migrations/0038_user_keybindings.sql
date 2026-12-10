CREATE TABLE IF NOT EXISTS user_keybindings (
    user_id TEXT PRIMARY KEY,
    bindings_json TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
