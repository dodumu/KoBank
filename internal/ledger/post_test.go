package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"KoBank/internal/database"
	"KoBank/internal/ledger"
)

// Needs a real database. Skipped unless TEST_DATABASE_URL is set.
// The ledger is append-only, so use a separate test database.
func TestPost(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	newAccount := func(kind string) (id int64) {
		var userID any // external accounts have no owner
		if kind != "external" {
			var u int64
			email := fmt.Sprintf("u%d@test.com", time.Now().UnixNano())
			if err := db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`, email).Scan(&u); err != nil {
				t.Fatal(err)
			}
			userID = u
		}
		if err := db.QueryRow(`INSERT INTO accounts (user_id, type, currency) VALUES ($1, $2, 'NGN') RETURNING id`, userID, kind).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	bank, alice, bob := newAccount("external"), newAccount("wallet"), newAccount("wallet")
	run := fmt.Sprint(time.Now().UnixNano()) // fresh keys on every run

	move := func(key string, from, to, amount int64) (int64, error) {
		return ledger.Post(ctx, db, "transfer", run+key,
			[]ledger.Entry{{AccountID: from, Amount: -amount}, {AccountID: to, Amount: amount}})
	}
	balance := func(id int64) (b int64) {
		if err := db.QueryRow(`SELECT balance FROM accounts WHERE id = $1`, id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}

	first, err := move("deposit", bank, alice, 1000)
	if err != nil {
		t.Fatal(err)
	}
	again, err := move("deposit", bank, alice, 1000)
	if err != nil || again != first || balance(alice) != 1000 {
		t.Fatalf("repeat: id %d want %d, err %v, balance %d", again, first, err, balance(alice))
	}

	_, err = ledger.Post(ctx, db, "transfer", run+"bad",
		[]ledger.Entry{{AccountID: alice, Amount: -100}, {AccountID: bob, Amount: 200}})
	if !errors.Is(err, ledger.ErrUnbalanced) {
		t.Fatalf("unbalanced: got %v", err)
	}

	// Ten spends of 300 at the same time: only three can fit into 1000.
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := move(fmt.Sprint("spend", i), alice, bob, 300)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ledger.ErrInsufficientFunds):
			t.Errorf("unexpected: %v", err)
		}
	}
	if ok != 3 || balance(alice) != 100 || balance(bob) != 900 {
		t.Fatalf("ok=%d alice=%d bob=%d", ok, balance(alice), balance(bob))
	}
}
