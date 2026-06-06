CREATE TABLE IF NOT EXISTS trainer (
    id BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    public_key TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS nonce (
    nonce TEXT PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_nonce_created_at ON nonce (created_at);

CREATE TABLE IF NOT EXISTS session (
    token       TEXT PRIMARY KEY,
    trainer_id  BIGINT REFERENCES trainer(id),
    expires_at  TIMESTAMPTZ NOT NULL
);