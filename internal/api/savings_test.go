package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"KoBank/internal/api"
	"KoBank/internal/database"
	"KoBank/internal/ledger"
)

func TestSavingsLock(t *testing.T) {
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

	var token string
	send := func(path, key, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: got %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
		return rec.Body.Bytes()
	}
	decode := func(data []byte, out any) {
		t.Helper()
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}

	run := fmt.Sprint(time.Now().UnixNano())
	creds := fmt.Sprintf(`{"email":"saver%s@test.com","password":"password123"}`, run)
	var user, goal struct{ ID int64 }
	decode(send("/signup", "", creds, http.StatusCreated), &user)
	var login struct{ Token string }
	decode(send("/login", "", creds, http.StatusOK), &login)
	token = login.Token

	// Fund the wallet from outside the app.
	var bank, wallet int64
	if err := db.QueryRow(`INSERT INTO accounts (type, currency) VALUES ('external', 'NGN') RETURNING id`).Scan(&bank); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT id FROM accounts WHERE user_id = $1 AND type = 'wallet'`, user.ID).Scan(&wallet); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Post(ctx, db, "deposit", "fund-"+run,
		[]ledger.Entry{{AccountID: bank, Amount: -1000}, {AccountID: wallet, Amount: 1000}}); err != nil {
		t.Fatal(err)
	}

	unlock := time.Now().Add(24 * time.Hour).Format(time.RFC3339)
	decode(send("/savings", "", fmt.Sprintf(`{"name":"Laptop","unlock_at":%q}`, unlock), http.StatusCreated), &goal)
	path := fmt.Sprintf("/savings/%d/", goal.ID)

	send(path+"deposit", "deposit-1", `{"amount":600}`, http.StatusOK)
	send(path+"withdraw", "withdraw-1", `{"amount":100}`, http.StatusUnprocessableEntity)

	// Tests cannot wait a day, so move the date into the past.
	if _, err := db.Exec(`UPDATE savings_goals SET unlock_at = now() - interval '1 minute' WHERE id = $1`, goal.ID); err != nil {
		t.Fatal(err)
	}
	send(path+"withdraw", "withdraw-2", `{"amount":100}`, http.StatusOK)

	var balance int64
	if err := db.QueryRow(`SELECT balance FROM accounts WHERE id = $1`, wallet).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if balance != 500 {
		t.Fatalf("wallet=%d, want 500", balance)
	}
}
