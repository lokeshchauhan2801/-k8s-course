// Command seed loads demo data (staff, customers, KB articles, tickets).
// It runs migrations first and is safe to run more than once:
//
//	go run ./cmd/seed
//	docker compose exec api /app/seed
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/db"
	"helpdesk-ai/internal/seed"
	"helpdesk-ai/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, cfg.DatabaseURL, nil)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	sum, err := seed.Run(ctx, store.New(pool))
	if err != nil {
		return err
	}
	fmt.Printf("seeded: %d users, %d KB articles, %d tickets (existing rows were kept)\n", sum.Users, sum.Articles, sum.Tickets)
	fmt.Println("demo logins:")
	for _, a := range seed.Accounts {
		fmt.Printf("  %-8s %-22s %s\n", a.Role, a.Email, a.Password)
	}
	fmt.Println("new tickets are triaged by the running API within the sweep interval (TRIAGE_SWEEP_INTERVAL, default 30s)")
	return nil
}
