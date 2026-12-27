package api_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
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
	"KoBank/internal/paystack"
)

// fakeGateway says every payment succeeded, for the amount it was started with.
type fakeGateway struct{ amounts sync.Map }

func (f *fakeGateway) Initialize(_ context.Context, _ string, amount int64, reference string) (string, error) {
	f.amounts.Store(reference, amount)
	return "https://pay.example/" + reference, nil
}

func (f *fakeGateway) Verify(_ context.Context, reference string) (paystack.Payment, error) {
	amount, _ := f.amounts.Load(reference)
	n, _ := amount.(int64)
	return paystack.Payment{Status: "success", Amount: n, Currency: "NGN"}, nil
}

func TestDepositCreditsOnce(t *testing.T) {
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
	handler, err := api.NewWithPayments(db, &fakeGateway{}, "whsec_test")
	if err != nil {
		t.Fatal(err)
	}

	send := func(method, path, header, value, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set(header, value)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder, want int, out any) {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("got %d, want %d: %s", rec.Code, want, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	creds := fmt.Sprintf(`{"email":"payer%d@test.com","password":"password123"}`, time.Now().UnixNano())
	var user struct{ ID int64 }
	decode(send("POST", "/signup", "Accept", "", creds), http.StatusCreated, &user)
	var login struct{ Token string }
	decode(send("POST", "/login", "Accept", "", creds), http.StatusOK, &login)
	var dep struct{ Reference string }
	decode(send("POST", "/deposits", "Authorization", "Bearer "+login.Token, `{"amount":50000}`), http.StatusCreated, &dep)

	body := fmt.Sprintf(`{"event":"charge.success","data":{"reference":%q}}`, dep.Reference)
	now := time.Now().Unix()
	mac := hmac.New(sha512.New, []byte("whsec_test"))
	fmt.Fprintf(mac, "%d.%s", now, body)
	signature := fmt.Sprintf("t=%d,v1=whk_1:%x", now, mac.Sum(nil))

	// Paystack may deliver the same event several times, even at once.
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := send("POST", "/webhooks/paystack", "Paystack-Signature", signature, body); rec.Code != http.StatusOK {
				t.Errorf("webhook: %d %s", rec.Code, rec.Body)
			}
		}()
	}
	wg.Wait()

	if rec := send("POST", "/webhooks/paystack", "Paystack-Signature", "t=1,v1=whk_1:00", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("forged webhook: got %d", rec.Code)
	}
	var balance int64
	if err := db.QueryRow(`SELECT balance FROM accounts WHERE user_id = $1 AND type = 'wallet'`, user.ID).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if balance != 50000 {
		t.Fatalf("balance=%d, want 50000", balance)
	}
}
