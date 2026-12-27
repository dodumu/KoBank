package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"KoBank/internal/api"
	"KoBank/internal/database"
	"KoBank/internal/paystack"
)

func main() {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := database.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	if err := database.Migrate(ctx, db); err != nil {
		log.Fatal(err)
	}

	var gateway api.Gateway // stays nil without a key
	if key := os.Getenv("PAYSTACK_SECRET_KEY"); key != "" {
		// Learning project: refuse to run with a key that moves real money.
		if !strings.HasPrefix(key, "sk_test_") {
			log.Fatal("PAYSTACK_SECRET_KEY must be a test key")
		}
		gateway = paystack.New(key)
	}

	handler, err := api.NewWithPayments(db, gateway, os.Getenv("PAYSTACK_WEBHOOK_SECRET"))
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{
		Addr:              ":8080",
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Println("listening on", server.Addr)
	log.Fatal(server.ListenAndServe())
}
