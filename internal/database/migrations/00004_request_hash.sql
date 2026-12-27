-- +goose Up
ALTER TABLE transactions ADD COLUMN request_hash BYTEA;

-- +goose Down
ALTER TABLE transactions DROP COLUMN request_hash;
