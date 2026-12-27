package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"KoBank/internal/ledger"
)

type transferRequest struct {
	ToEmail string `json:"to_email"`
	Amount  int64  `json:"amount"` // kobo
}

// transfer moves naira from the logged-in user to another user.
func (s *server) transfer(w http.ResponseWriter, r *http.Request, userID int64) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 100 {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header of 8 to 100 characters is required")
		return
	}
	var req transferRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	// A negative amount would pull money from the recipient.
	if req.Amount <= 0 {
		writeError(w, http.StatusBadRequest, "amount must be more than zero")
		return
	}

	// The sender comes from the session, never from the request body.
	var from, to int64
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id FROM accounts WHERE user_id = $1 AND type = 'wallet' AND currency = 'NGN'`,
		userID).Scan(&from)
	if err != nil {
		serverError(w, err)
		return
	}
	err = s.db.QueryRowContext(r.Context(),
		`SELECT a.id FROM accounts a JOIN users u ON u.id = a.user_id
		 WHERE u.email = $1 AND a.type = 'wallet' AND a.currency = 'NGN'`,
		strings.ToLower(strings.TrimSpace(req.ToEmail))).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "recipient not found")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if from == to {
		writeError(w, http.StatusBadRequest, "you cannot send money to yourself")
		return
	}

	// The user ID keeps one user's keys from colliding with another's.
	id, err := ledger.Post(r.Context(), s.db, "transfer", fmt.Sprintf("transfer:%d:%s", userID, key),
		[]ledger.Entry{{AccountID: from, Amount: -req.Amount}, {AccountID: to, Amount: req.Amount}})
	switch {
	case errors.Is(err, ledger.ErrInsufficientFunds):
		writeError(w, http.StatusUnprocessableEntity, "insufficient funds")
	case errors.Is(err, ledger.ErrKeyReused):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ledger.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid amount")
	case err != nil:
		serverError(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]int64{"transaction_id": id})
	}
}
