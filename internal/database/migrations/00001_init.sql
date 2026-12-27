-- +goose Up
CREATE TABLE users (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    BIGINT REFERENCES users (id),
    type       TEXT NOT NULL CHECK (type IN ('wallet', 'savings', 'escrow', 'external')),
    currency   CHAR(3) NOT NULL,
    balance    BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT balance_not_negative CHECK (type = 'external' OR balance >= 0),
    CONSTRAINT owner_required CHECK (type IN ('escrow', 'external') OR user_id IS NOT NULL)
);

CREATE UNIQUE INDEX one_wallet_per_currency
    ON accounts (user_id, currency) WHERE type = 'wallet';

CREATE TABLE savings_goals (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id BIGINT NOT NULL UNIQUE REFERENCES accounts (id),
    name       TEXT NOT NULL,
    unlock_at  TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE transactions (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    type            TEXT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE entries (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transaction_id BIGINT NOT NULL REFERENCES transactions (id),
    account_id     BIGINT NOT NULL REFERENCES accounts (id),
    amount         BIGINT NOT NULL CHECK (amount <> 0)
);

CREATE INDEX entries_account_id ON entries (account_id);
CREATE INDEX entries_transaction_id ON entries (transaction_id);

-- +goose Down
DROP TABLE entries, transactions, savings_goals, accounts, users;
