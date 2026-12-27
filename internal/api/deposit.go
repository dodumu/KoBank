package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"KoBank/internal/ledger"
	"KoBank/internal/paystack"
)

// Gateway is what the API needs from a payment provider. Tests use a fake one.
type Gateway interface {
	Initialize(ctx context.Context, email string, amount int64, reference string) (string, error)
	Verify(ctx context.Context, reference string) (paystack.Payment, error)
}

var errNotPaid = errors.New("payment is not complete")

// startDeposit records what we expect, then asks Paystack for a payment page.
func (s *server) startDeposit(w http.ResponseWriter, r *http.Request, userID int64) {
	var req struct {
		Amount int64 `json:"amount"` // kobo
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Amount < 10_000 || req.Amount > 100_000_000 {
		writeError(w, http.StatusBadRequest, "amount must be 10000 to 100000000 kobo")
		return
	}
	var email string
	if err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = $1`, userID).Scan(&email); err != nil {
		serverError(w, err)
		return
	}

	reference := "kb-" + rand.Text()
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO deposits (reference, user_id, amount) VALUES ($1, $2, $3)`,
		reference, userID, req.Amount); err != nil {
		serverError(w, err)
		return
	}
	url, err := s.gateway.Initialize(r.Context(), email, req.Amount, reference)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"reference": reference, "payment_url": url})
}

func (s *server) verifyDeposit(w http.ResponseWriter, r *http.Request, userID int64) {
	reference := r.PathValue("reference")
	var owner int64
	err := s.db.QueryRowContext(r.Context(),
		`SELECT user_id FROM deposits WHERE reference = $1`, reference).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		writeError(w, http.StatusNotFound, "deposit not found")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	err = s.settle(r.Context(), reference)
	if errors.Is(err, errNotPaid) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "completed"})
}

// paystackWebhook is called by Paystack, so a signature replaces the login.
func (s *server) paystackWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read body")
		return
	}
	// Check the raw bytes before parsing: any change breaks the signature.
	if !paystack.ValidSignature(s.webhookSecret, r.Header.Get("Paystack-Signature"), body, time.Now()) {
		writeError(w, http.StatusUnauthorized, "bad signature")
		return
	}
	var event struct {
		Event string `json:"event"`
		Data  struct {
			Reference string `json:"reference"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if event.Event == "charge.success" {
		err := s.settle(r.Context(), event.Data.Reference)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil // not one of ours: a retry would not help
		}
		if err != nil {
			serverError(w, err) // a non-200 makes Paystack try again
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// settle credits a paid deposit. It is safe to call many times, even at once:
// the ledger key is built from the reference, so money moves only once.
func (s *server) settle(ctx context.Context, reference string) error {
	var userID, amount int64
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, amount FROM deposits WHERE reference = $1`, reference).Scan(&userID, &amount)
	if err != nil {
		return fmt.Errorf("find deposit: %w", err)
	}

	// Trust Paystack's answer, not what the caller claims.
	p, err := s.gateway.Verify(ctx, reference)
	if err != nil {
		return err
	}
	if p.Status != "success" {
		return errNotPaid
	}
	if p.Amount != amount || p.Currency != "NGN" {
		return fmt.Errorf("deposit %s: paid %d %s, expected %d NGN", reference, p.Amount, p.Currency, amount)
	}

	var source, wallet int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM accounts WHERE code = 'paystack:NGN'`).Scan(&source); err != nil {
		return fmt.Errorf("find paystack account: %w", err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM accounts WHERE user_id = $1 AND type = 'wallet' AND currency = 'NGN'`,
		userID).Scan(&wallet); err != nil {
		return fmt.Errorf("find wallet: %w", err)
	}
	if _, err := ledger.Post(ctx, s.db, "deposit", "paystack:"+reference,
		[]ledger.Entry{{AccountID: source, Amount: -amount}, {AccountID: wallet, Amount: amount}}); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE deposits SET status = 'completed' WHERE reference = $1`, reference)
	return err
}
