CREATE TABLE IF NOT EXISTS bout_coach_plans (
    bout_id TEXT NOT NULL,
    side TEXT NOT NULL,
    target_period INT NOT NULL,
    target_jam INT NOT NULL,
    jammer_id TEXT NOT NULL DEFAULT '',
    pivot_id TEXT NOT NULL DEFAULT '',
    blockers_json TEXT NOT NULL DEFAULT '[]',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (bout_id, side)
);
