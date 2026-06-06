CREATE TABLE IF NOT EXISTS trainer (
    public_key BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS challenge (
    public_key BIGINT PRIMARY KEY REFERENCES trainer(public_key),
    nonce TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_challenge_created_at ON challenge (created_at);

CREATE TABLE IF NOT EXISTS session (
    token       TEXT PRIMARY KEY,
    trainer_id  BIGINT REFERENCES trainer(public_key),
    expires_at  TIMESTAMPTZ NOT NULL
);