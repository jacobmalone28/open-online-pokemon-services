CREATE TABLE friend_request (
    from_account_id UUID NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    to_account_id UUID NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (from_account_id, to_account_id),
    CHECK (from_account_id <> to_account_id)
);

CREATE INDEX friend_request_to_account_id_idx
    ON friend_request (to_account_id);

CREATE TABLE friend (
    account_id UUID NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    friend_account_id UUID NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (account_id, friend_account_id),
    CHECK (account_id <> friend_account_id)
);

CREATE INDEX friend_friend_account_id_idx
    ON friend (friend_account_id);
