CREATE TABLE profile (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID UNIQUE NOT NULL REFERENCES account (id),
    username TEXT NOT NULL CHECK (char_length(username) <= 32 AND username ~ '[^[:space:]]'),
    icon TEXT NOT NULL CHECK (icon ~ '[^[:space:]]'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);