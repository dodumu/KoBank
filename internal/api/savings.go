package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"KoBank/internal/ledger"
)

type goal struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	UnlockAt time.Time `json:"unlock_at"`
	Balance  int64     `json:"balance"` // kobo
}

// createGoal makes a savings account and its lock date together.
func (s *server) createGoal(w http.ResponseWriter, r *http.Request, userID int64) {
	var req struct {
		Name     string    `json:"name"`
		UnlockAt time.Time `json:"unlock_at"` // e.g. 2027-06-01T00:00:00+01:00
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON or date")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 100 || !req.UnlockAt.After(time.Now()) {
		writeError(w, http.StatusBadRequest, "need a name and an unlock date in the future")
		return
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()

	var accountID, id int64
	err = tx.QueryRowContext(r.Context(),
		`INSERT INTO accounts (user_id, type, currency) VALUES ($1, 'savings', 'NGN') RETURNING id`,
		userID).Scan(&accountID)
	if err != nil {
		serverError(w, err)
		return
	}
	err = tx.QueryRowContext(r.Context(),
		`INSERT INTO savings_goals (account_id, name, unlock_at) VALUES ($1, $2, $3) RETURNING id`,
		accountID, req.Name, req.UnlockAt).Scan(&id)
	if err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *server) listGoals(w http.ResponseWriter, r *http.Request, userID int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT g.id, g.name, g.unlock_at, a.balance
		 FROM savings_goals g JOIN accounts a ON a.id = g.account_id
		 WHERE a.user_id = $1 ORDER BY g.id`, userID)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	list := []goal{}
	for rows.Next() {
		var g goal
		if err := rows.Scan(&g.ID, &g.Name, &g.UnlockAt, &g.Balance); err != nil {
			serverError(w, err)
			return
		}
		list = append(list, g)
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) deposit(w http.ResponseWriter, r *http.Request, userID int64) {
	s.moveSavings(w, r, userID, "savings_deposit")
}

func (s *server) withdraw(w http.ResponseWriter, r *http.Request, userID int64) {
	s.moveSavings(w, r, userID, "savings_withdraw")
}

// moveSavings moves money between the user's wallet and one of their goals.
func (s *server) moveSavings(w http.ResponseWriter, r *http.Request, userID int64, kind string) {
	goalID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "goal not found")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 100 {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header of 8 to 100 characters is required")
		return
	}
	var req struct {
		Amount int64 `json:"amount"` // kobo
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Amount <= 0 {
		writeError(w, http.StatusBadRequest, "amount must be more than zero")
		return
	}

	// Both accounts must belong to the logged-in user.
	var savings, wallet int64
	err = s.db.QueryRowContext(r.Context(),
		`SELECT a.id, w.id
		 FROM savings_goals g
		 JOIN accounts a ON a.id = g.account_id
		 JOIN accounts w ON w.user_id = a.user_id AND w.type = 'wallet' AND w.currency = a.currency
		 WHERE g.id = $1 AND a.user_id = $2`, goalID, userID).Scan(&savings, &wallet)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "goal not found")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}

	from, to := wallet, savings
	if kind == "savings_withdraw" {
		from, to = savings, wallet
	}
	id, err := ledger.Post(r.Context(), s.db, kind, fmt.Sprintf("savings:%d:%s", userID, key),
		[]ledger.Entry{{AccountID: from, Amount: -req.Amount}, {AccountID: to, Amount: req.Amount}})
	switch {
	case errors.Is(err, ledger.ErrLocked), errors.Is(err, ledger.ErrInsufficientFunds):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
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
