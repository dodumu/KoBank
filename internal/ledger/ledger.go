// Package ledger is the only code that is allowed to move money.
package ledger

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Entry is one line of a transaction. Amount is in the smallest unit
// (kobo, cents): positive adds to the account, negative takes from it.
type Entry struct {
	AccountID int64
	Amount    int64
}

var (
	ErrInvalid           = errors.New("invalid transaction")
	ErrUnbalanced        = errors.New("entries do not add up to zero")
	ErrInsufficientFunds = errors.New("insufficient funds")
)

// Limits that stop the int64 sums below from overflowing.
const (
	maxAmount  = 1_000_000_000_000_000
	maxEntries = 100
)

func validate(kind, key string, entries []Entry) error {
	if kind == "" || key == "" || len(entries) < 2 || len(entries) > maxEntries {
		return ErrInvalid
	}
	for _, e := range entries {
		if e.Amount == 0 || e.Amount > maxAmount || e.Amount < -maxAmount {
			return ErrInvalid
		}
	}
	return nil
}

// Post records a transaction and updates balances: all of it, or none of it.
// Posting the same key again returns the first transaction's ID.
func Post(ctx context.Context, db *sql.DB, kind, key string, entries []Entry) (int64, error) {
	if err := validate(kind, key, entries); err != nil {
		return 0, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() // does nothing after a successful Commit

	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO transactions (type, idempotency_key) VALUES ($1, $2)
		 ON CONFLICT (idempotency_key) DO NOTHING
		 RETURNING id`, kind, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) { // the key was already used
		err = tx.QueryRowContext(ctx,
			`SELECT id FROM transactions WHERE idempotency_key = $1`, key).Scan(&id)
		if err != nil {
			return 0, fmt.Errorf("find transaction: %w", err)
		}
		return id, nil
	}
	if err != nil {
		return 0, fmt.Errorf("insert transaction: %w", err)
	}

	// Always lock accounts in the same order, to avoid deadlocks.
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b Entry) int { return cmp.Compare(a.AccountID, b.AccountID) })

	totals := map[string]int64{} // currency -> sum
	for _, e := range sorted {
		var currency string
		err := tx.QueryRowContext(ctx,
			`UPDATE accounts SET balance = balance + $1 WHERE id = $2 RETURNING currency`,
			e.Amount, e.AccountID).Scan(&currency)
		if isCheckViolation(err) {
			return 0, ErrInsufficientFunds
		}
		if err != nil {
			return 0, fmt.Errorf("update account %d: %w", e.AccountID, err)
		}
		totals[currency] += e.Amount

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO entries (transaction_id, account_id, amount) VALUES ($1, $2, $3)`,
			id, e.AccountID, e.Amount); err != nil {
			return 0, fmt.Errorf("insert entry: %w", err)
		}
	}

	for _, sum := range totals {
		if sum != 0 {
			return 0, ErrUnbalanced
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return id, nil
}

// isCheckViolation reports whether PostgreSQL rejected a CHECK constraint.
func isCheckViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23514"
}
