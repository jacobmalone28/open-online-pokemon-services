DROP TABLE IF EXISTS session;

CREATE TABLE IF NOT EXISTS session (
    token       TEXT PRIMARY KEY,
    trainer_id  TEXT NOT NULL REFERENCES trainer(public_key) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
