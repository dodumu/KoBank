-- +goose Up

-- A name for system accounts, so the code can find them.
ALTER TABLE accounts ADD COLUMN code TEXT UNIQUE;
INSERT INTO accounts (type, currency, code) VALUES ('external', 'NGN', 'paystack:NGN');

CREATE TABLE deposits (
    reference  TEXT PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users (id),
    amount     BIGINT NOT NULL CHECK (amount > 0),
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE deposits;
DELETE FROM accounts WHERE code = 'paystack:NGN';
ALTER TABLE accounts DROP COLUMN code;
