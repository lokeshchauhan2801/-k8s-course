// Package app wires configuration, database, HTTP server and background
// workers together. cmd/api is a thin wrapper around Run.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.uber.org/zap"

	"helpdesk-ai/internal/api"
	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/db"
	"helpdesk-ai/internal/store"
)

// Run starts the API and blocks until ctx is cancelled, then shuts down.
func Run(ctx context.Context, cfg config.Config, log *zap.Logger) error {
	startCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	pool, err := db.Open(startCtx, cfg.DatabaseURL, nil)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(startCtx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	st := store.New(pool)

	if err := SeedAdmin(startCtx, st, cfg, log); err != nil {
		return err
	}

	srv := api.New(api.Options{
		Store:  st,
		Tokens: auth.NewManager(cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL),
		Logger: log,
	})
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server listening", zap.String("addr", cfg.HTTPAddr))
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutCtx, cancelShut := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShut()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		log.Error("http shutdown", zap.Error(err))
	}
	log.Info("shutdown complete")
	return nil
}

// SeedAdmin creates the configured admin account on first start.
func SeedAdmin(ctx context.Context, st *store.Store, cfg config.Config, log *zap.Logger) error {
	if cfg.AdminPassword == "" {
		log.Warn("ADMIN_PASSWORD not set; skipping admin seed")
		return nil
	}
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	u, created, err := st.EnsureAdmin(ctx, cfg.AdminEmail, cfg.AdminName, hash)
	if err != nil {
		return fmt.Errorf("seed admin: %w", err)
	}
	if created {
		log.Info("admin account created", zap.String("email", u.Email))
	}
	return nil
}
