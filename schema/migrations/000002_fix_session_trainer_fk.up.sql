-- Normalize session.trainer_id to reference trainer(id) as BIGINT.
-- This migration is written to be safe with existing databases created from the previous schema.

DROP TABLE IF EXISTS session_new;

CREATE TABLE session_new (
    token       TEXT PRIMARY KEY,
    trainer_id  BIGINT NOT NULL REFERENCES trainer(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO session_new (token, trainer_id, created_at)
SELECT
    s.token,
    COALESCE(t_by_id.id, t_by_pk.id) AS trainer_id,
    s.created_at
FROM session s
LEFT JOIN trainer t_by_id ON s.trainer_id::text = t_by_id.id::text
LEFT JOIN trainer t_by_pk ON s.trainer_id::text = t_by_pk.public_key
WHERE COALESCE(t_by_id.id, t_by_pk.id) IS NOT NULL;

DROP TABLE IF EXISTS session;
ALTER TABLE session_new RENAME TO session;
