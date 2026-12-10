// Package testutil gives integration tests an isolated, migrated database.
//
// Tests that need Postgres call NewDB. It reads TEST_DATABASE_URL and skips
// the test when it is unset, so `go test ./...` still passes without a
// database. Each call creates its own schema, so packages can run in parallel.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"helpdesk-ai/internal/db"
)

// NewDB returns a pool whose search_path points at a fresh, migrated schema.
// The schema is dropped when the test finishes.
func NewDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, _ := newDB(t)
	return pool
}

// NewDatabaseURL is like NewDB but returns a connection string whose
// search_path selects the fresh schema, for code that opens its own pool.
func NewDatabaseURL(t testing.TB) string {
	t.Helper()
	_, url := newDB(t)
	return url
}

func newDB(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "test_" + hex.EncodeToString(b)

	admin, err := db.Open(ctx, url, nil)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}

	pool, err := db.Open(ctx, url, map[string]string{"search_path": schema})
	if err != nil {
		admin.Close()
		t.Fatalf("open pool: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	return pool, url + sep + "search_path=" + schema
}
