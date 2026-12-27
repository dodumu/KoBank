// Package paystack talks to the Paystack API.
package paystack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	Key     string
	BaseURL string // tests point this at a fake server
	HTTP    *http.Client
}

func New(key string) *Client {
	return &Client{
		Key:     key,
		BaseURL: "https://api.paystack.co",
		HTTP:    &http.Client{Timeout: 15 * time.Second}, // never wait forever
	}
}

// Payment is what Paystack says happened.
type Payment struct {
	Status   string `json:"status"`
	Amount   int64  `json:"amount"` // kobo
	Currency string `json:"currency"`
}

// Initialize creates a payment and returns the page where the user pays.
func (c *Client) Initialize(ctx context.Context, email string, amount int64, reference string) (string, error) {
	body, err := json.Marshal(map[string]any{"email": email, "amount": amount, "reference": reference})
	if err != nil {
		return "", err
	}
	var data struct {
		URL string `json:"authorization_url"`
	}
	err = c.do(ctx, http.MethodPost, "/transaction/initialize", body, &data)
	return data.URL, err
}

// Verify asks Paystack for the true state of a payment.
func (c *Client) Verify(ctx context.Context, reference string) (Payment, error) {
	var p Payment
	err := c.do(ctx, http.MethodGet, "/transaction/verify/"+url.PathEscape(reference), nil, &p)
	return p, err
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("paystack: %w", err)
	}
	defer resp.Body.Close()

	var envelope struct {
		Status  bool            `json:"status"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&envelope); err != nil {
		return fmt.Errorf("paystack: HTTP %d: %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || !envelope.Status {
		return fmt.Errorf("paystack: HTTP %d: %s", resp.StatusCode, envelope.Message)
	}
	return json.Unmarshal(envelope.Data, out)
}
