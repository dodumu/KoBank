package paystack

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestValidSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"event":"charge.success"}`)
	mac := hmac.New(sha512.New, []byte("whsec_test"))
	fmt.Fprintf(mac, "%d.%s", now.Unix(), body)
	header := fmt.Sprintf("t=%d,v1=whk_1:%x", now.Unix(), mac.Sum(nil))

	if !ValidSignature("whsec_test", header, body, now) {
		t.Error("genuine webhook rejected")
	}
	if ValidSignature("whsec_other", header, body, now) {
		t.Error("wrong secret accepted")
	}
	if ValidSignature("whsec_test", header, []byte(`{"event":"changed"}`), now) {
		t.Error("changed body accepted")
	}
	if ValidSignature("whsec_test", header, body, now.Add(time.Hour)) {
		t.Error("old webhook accepted")
	}
}

func TestVerify(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transaction/verify/ref1" || r.Header.Get("Authorization") != "Bearer sk_test_x" {
			t.Errorf("bad request: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"status":true,"data":{"status":"success","amount":5000,"currency":"NGN"}}`)
	}))
	defer fake.Close()

	c := New("sk_test_x")
	c.BaseURL = fake.URL
	got, err := c.Verify(context.Background(), "ref1")
	if err != nil || got != (Payment{Status: "success", Amount: 5000, Currency: "NGN"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
