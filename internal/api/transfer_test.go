package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"KoBank/internal/api"
	"KoBank/internal/database"
	"KoBank/internal/ledger"
)

func TestTransfer(t *testing.T) {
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
	handler, err := api.New(db)
	if err != nil {
		t.Fatal(err)
	}

	send := func(path, token, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	run := fmt.Sprint(time.Now().UnixNano())
	alice, bob := "alice"+run+"@test.com", "bob"+run+"@test.com"
	for _, email := range []string{alice, bob} {
		rec := send("/signup", "", "", fmt.Sprintf(`{"email":%q,"password":"password123"}`, email))
		if rec.Code != http.StatusCreated {
			t.Fatal(rec.Body)
		}
	}
	var login struct{ Token string }
	rec := send("/login", "", "", fmt.Sprintf(`{"email":%q,"password":"password123"}`, alice))
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}

	// Give Alice 1000 kobo from outside the app.
	walletOf := func(email string) (id, balance int64) {
		if err := db.QueryRow(`SELECT a.id, a.balance FROM accounts a JOIN users u ON u.id = a.user_id WHERE u.email = $1`, email).Scan(&id, &balance); err != nil {
			t.Fatal(err)
		}
		return id, balance
	}
	var bank int64
	if err := db.QueryRow(`INSERT INTO accounts (type, currency) VALUES ('external', 'NGN') RETURNING id`).Scan(&bank); err != nil {
		t.Fatal(err)
	}
	aliceID, _ := walletOf(alice)
	if _, err := ledger.Post(ctx, db, "deposit", "test-deposit-"+run,
		[]ledger.Entry{{AccountID: bank, Amount: -1000}, {AccountID: aliceID, Amount: 1000}}); err != nil {
		t.Fatal(err)
	}

	pay := func(key string, amount int) int {
		return send("/transfers", login.Token, key, fmt.Sprintf(`{"to_email":%q,"amount":%d}`, bob, amount)).Code
	}

	// The same request five times at once must pay once.
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code := pay("same-key-1", 400); code != http.StatusOK {
				t.Errorf("replay: got %d", code)
			}
		}()
	}
	wg.Wait()

	for _, c := range []struct {
		key    string
		amount int
		want   int
	}{
		{"same-key-1", 500, http.StatusConflict},
		{"too-much-1", 9999, http.StatusUnprocessableEntity},
		{"negative-1", -100, http.StatusBadRequest},
	} {
		if got := pay(c.key, c.amount); got != c.want {
			t.Errorf("%s: got %d, want %d", c.key, got, c.want)
		}
	}

	_, a := walletOf(alice)
	_, b := walletOf(bob)
	if a != 600 || b != 400 {
		t.Fatalf("alice=%d bob=%d, want 600 and 400", a, b)
	}
}
