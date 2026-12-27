// Package api turns HTTP requests into database work.
package api

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

type server struct {
	db        *sql.DB
	dummyHash string // checked when the email is unknown

	gateway       Gateway // nil when payments are switched off
	webhookSecret string
}

// New returns the router without the payment endpoints.
func New(db *sql.DB) (http.Handler, error) {
	return NewWithPayments(db, nil, "")
}

// NewWithPayments adds deposits. An empty webhookSecret leaves the webhook off.
func NewWithPayments(db *sql.DB, gateway Gateway, webhookSecret string) (http.Handler, error) {
	dummy, err := hashPassword("not a real password")
	if err != nil {
		return nil, err
	}
	s := &server{db: db, dummyHash: dummy, gateway: gateway, webhookSecret: webhookSecret}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("POST /signup", s.signup)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /wallets", s.requireUser(s.wallets))
	mux.HandleFunc("POST /transfers", s.requireUser(s.transfer))
	mux.HandleFunc("POST /savings", s.requireUser(s.createGoal))
	mux.HandleFunc("GET /savings", s.requireUser(s.listGoals))
	mux.HandleFunc("POST /savings/{id}/deposit", s.requireUser(s.deposit))
	mux.HandleFunc("POST /savings/{id}/withdraw", s.requireUser(s.withdraw))
	if gateway != nil {
		mux.HandleFunc("POST /deposits", s.requireUser(s.startDeposit))
		mux.HandleFunc("POST /deposits/{reference}/verify", s.requireUser(s.verifyDeposit))
		if webhookSecret != "" {
			mux.HandleFunc("POST /webhooks/paystack", s.paystackWebhook)
		}
	}
	return mux, nil
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) signup(w http.ResponseWriter, r *http.Request) {
	c, ok := readCredentials(w, r)
	if !ok {
		return
	}
	addr, err := mail.ParseAddress(c.Email)
	if err != nil || addr.Address != c.Email || len(c.Password) < 8 || len(c.Password) > 128 {
		writeError(w, http.StatusBadRequest, "need a valid email and a password of 8 to 128 characters")
		return
	}
	hash, err := hashPassword(c.Password)
	if err != nil {
		serverError(w, err)
		return
	}

	// The user and their wallet are created together, or not at all.
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()

	var userID int64
	err = tx.QueryRowContext(r.Context(),
		`INSERT INTO users (email, password_hash) VALUES ($1, $2) RETURNING id`,
		c.Email, hash).Scan(&userID)
	if isUniqueViolation(err) {
		writeError(w, http.StatusConflict, "email already registered")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	if _, err := tx.ExecContext(r.Context(),
		`INSERT INTO accounts (user_id, type, currency) VALUES ($1, 'wallet', 'NGN')`,
		userID); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": userID})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	c, ok := readCredentials(w, r)
	if !ok {
		return
	}
	var userID int64
	stored := s.dummyHash
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, password_hash FROM users WHERE email = $1`, c.Email).Scan(&userID, &stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}
	// Always hash, so response time does not reveal which emails exist.
	if !checkPassword(stored, c.Password) || userID == 0 {
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}

	token := rand.Text()
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		hashToken(token), userID, time.Now().Add(24*time.Hour)); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

// requireUser is middleware: it runs before the handler and finds the user.
func (s *server) requireUser(next func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			writeError(w, http.StatusUnauthorized, "log in first")
			return
		}
		var userID int64
		err := s.db.QueryRowContext(r.Context(),
			`SELECT user_id FROM sessions WHERE token_hash = $1 AND expires_at > now()`,
			hashToken(token)).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "log in first")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		next(w, r, userID)
	}
}

type wallet struct {
	ID       int64  `json:"id"`
	Currency string `json:"currency"`
	Balance  int64  `json:"balance"` // kobo, cents
}

// wallets uses the user ID from the session, never one sent by the client.
func (s *server) wallets(w http.ResponseWriter, r *http.Request, userID int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, currency, balance FROM accounts WHERE user_id = $1 AND type = 'wallet' ORDER BY id`,
		userID)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()

	list := []wallet{}
	for rows.Next() {
		var item wallet
		if err := rows.Scan(&item.ID, &item.Currency, &item.Balance); err != nil {
			serverError(w, err)
			return
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func readCredentials(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	var c credentials
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return c, false
	}
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	return c, true
}

// Only the hash is stored: a leaked table holds no usable tokens.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23505"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Println("write response:", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// The details go to the log; the client learns nothing about our internals.
func serverError(w http.ResponseWriter, err error) {
	log.Println("server error:", err)
	writeError(w, http.StatusInternalServerError, "something went wrong")
}
