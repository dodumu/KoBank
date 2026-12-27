// Package ledger is the only code that is allowed to move money.
package ledger

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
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
	ErrLocked            = errors.New("savings are locked until the unlock date")
	ErrKeyReused         = errors.New("idempotency key already used for a different request")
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
// Repeating a request returns the first transaction's ID. Reusing its key for a
// different request returns ErrKeyReused.
func Post(ctx context.Context, db *sql.DB, kind, key string, entries []Entry) (int64, error) {
	if err := validate(kind, key, entries); err != nil {
		return 0, err
	}

	// One fixed order: avoids deadlocks and gives a stable fingerprint.
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b Entry) int { return cmp.Compare(a.AccountID, b.AccountID) })

	hash := fingerprint(kind, sorted)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() // does nothing after a successful Commit

	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO transactions (type, idempotency_key, request_hash) VALUES ($1, $2, $3)
		 ON CONFLICT (idempotency_key) DO NOTHING
		 RETURNING id`, kind, key, hash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) { // the key was already used
		var first []byte
		err = tx.QueryRowContext(ctx,
			`SELECT id, request_hash FROM transactions WHERE idempotency_key = $1`, key).Scan(&id, &first)
		if err != nil {
			return 0, fmt.Errorf("find transaction: %w", err)
		}
		if !bytes.Equal(first, hash) {
			return 0, ErrKeyReused
		}
		return id, nil
	}
	if err != nil {
		return 0, fmt.Errorf("insert transaction: %w", err)
	}

	totals := map[string]int64{} // currency -> sum
	for _, e := range sorted {
		var currency string
		var locked bool
		err := tx.QueryRowContext(ctx,
			`UPDATE accounts SET balance = balance + $1 WHERE id = $2
			 RETURNING currency, EXISTS (
			     SELECT 1 FROM savings_goals g
			     WHERE g.account_id = accounts.id AND g.unlock_at > now())`,
			e.Amount, e.AccountID).Scan(&currency, &locked)
		if isCheckViolation(err) {
			return 0, ErrInsufficientFunds
		}
		if err != nil {
			return 0, fmt.Errorf("update account %d: %w", e.AccountID, err)
		}
		// Money may go into locked savings, but not out.
		if locked && e.Amount < 0 {
			return 0, ErrLocked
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

// fingerprint identifies what was asked for, so a replay can be compared.
func fingerprint(kind string, sorted []Entry) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%q", kind)
	for _, e := range sorted {
		fmt.Fprintf(h, "|%d:%d", e.AccountID, e.Amount)
	}
	return h.Sum(nil)
}

// isCheckViolation reports whether PostgreSQL rejected a CHECK constraint.
func isCheckViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23514"
}
