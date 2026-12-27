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
)

func TestUsersSeeOnlyTheirWallets(t *testing.T) {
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

	call := func(method, path, token, body string, wantStatus int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, rec.Code, wantStatus, rec.Body)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var walletIDs []int64
	for _, name := range []string{"alice", "bob"} {
		body := fmt.Sprintf(`{"email":"%s%d@test.com","password":"password123"}`, name, time.Now().UnixNano())
		call("POST", "/signup", "", body, http.StatusCreated, nil)
		call("POST", "/signup", "", body, http.StatusConflict, nil)

		var login struct{ Token string }
		call("POST", "/login", "", body, http.StatusOK, &login)

		var wallets []struct{ ID int64 }
		call("GET", "/wallets", login.Token, "", http.StatusOK, &wallets)
		if len(wallets) != 1 {
			t.Fatalf("got %d wallets, want 1", len(wallets))
		}
		walletIDs = append(walletIDs, wallets[0].ID)
	}
	if walletIDs[0] == walletIDs[1] {
		t.Fatal("two users see the same wallet")
	}
	call("GET", "/wallets", "", "", http.StatusUnauthorized, nil)
	call("GET", "/wallets", "made-up", "", http.StatusUnauthorized, nil)
}
