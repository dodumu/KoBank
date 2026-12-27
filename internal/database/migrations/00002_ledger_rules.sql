-- +goose Up

-- +goose StatementBegin
CREATE FUNCTION reject_change() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER entries_append_only
    BEFORE UPDATE OR DELETE ON entries
    FOR EACH ROW EXECUTE FUNCTION reject_change();

CREATE TRIGGER transactions_append_only
    BEFORE UPDATE OR DELETE ON transactions
    FOR EACH ROW EXECUTE FUNCTION reject_change();

-- +goose StatementBegin
CREATE FUNCTION check_balanced() RETURNS trigger AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM entries e
        JOIN accounts a ON a.id = e.account_id
        WHERE e.transaction_id = NEW.transaction_id
        GROUP BY a.currency
        HAVING SUM(e.amount) <> 0
    ) THEN
        RAISE EXCEPTION 'transaction % does not balance', NEW.transaction_id;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- DEFERRED: checked at COMMIT, after all the entries are in.
CREATE CONSTRAINT TRIGGER entries_balanced
    AFTER INSERT ON entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION check_balanced();

-- +goose Down
DROP TRIGGER entries_balanced ON entries;
DROP TRIGGER entries_append_only ON entries;
DROP TRIGGER transactions_append_only ON transactions;
DROP FUNCTION check_balanced();
DROP FUNCTION reject_change();
