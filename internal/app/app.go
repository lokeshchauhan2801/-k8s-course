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

	"helpdesk-ai/internal/ai"
	"helpdesk-ai/internal/api"
	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/db"
	"helpdesk-ai/internal/store"
	"helpdesk-ai/internal/triage"
	"helpdesk-ai/internal/worker"
)

// Run starts the API and blocks until ctx is cancelled, then shuts down.
func Run(ctx context.Context, cfg config.Config, log *zap.Logger) error {
	startCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	dbPool, err := db.Open(startCtx, cfg.DatabaseURL, nil)
	if err != nil {
		return err
	}
	defer dbPool.Close()
	if err := db.Migrate(startCtx, dbPool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	st := store.New(dbPool)

	if err := SeedAdmin(startCtx, st, cfg, log); err != nil {
		return err
	}

	// Background triage: the pool starts before the HTTP server so new
	// tickets can be enqueued, and Resume picks up work left from a restart.
	var pool *worker.Pool
	opts := api.Options{
		Store:  st,
		Tokens: auth.NewManager(cfg.JWTSecret, cfg.AccessTokenTTL, cfg.RefreshTokenTTL),
		Logger: log,

		CORSOrigins:    cfg.CORSOrigins,
		RateLimitRPS:   cfg.RateLimitRPS,
		RateLimitBurst: cfg.RateLimitBurst,
		AuthPerMinute:  cfg.AuthRateRPM,
		TrustProxy:     cfg.TrustProxy,
	}
	if cfg.TriageEnabled {
		pool = NewPool(cfg, st, log)
		pool.Start()
		n, err := pool.Resume(startCtx)
		if err != nil {
			return fmt.Errorf("resume triage: %w", err)
		}
		log.Info("triage resumed", zap.Int("enqueued", n))
		opts.Triage = pool
	} else {
		log.Warn("TRIAGE_ENABLED=false; tickets will stay pending")
	}
	srv := api.New(opts)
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
		if pool != nil {
			_ = pool.Stop(context.Background())
		}
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutCtx, cancelShut := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShut()
	// Order matters: stop accepting requests first (no new enqueues), then
	// stop the pool (running jobs go back to pending), then close the DB.
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		log.Error("http shutdown", zap.Error(err))
	}
	if pool != nil {
		if err := pool.Stop(shutCtx); err != nil {
			log.Error("triage pool shutdown", zap.Error(err))
		}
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

// NewTriager builds the triage agent from config.
func NewTriager(cfg config.Config, st *store.Store, log *zap.Logger) *triage.Triager {
	return &triage.Triager{
		LLM:      ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMTimeout),
		KB:       st,
		Model:    cfg.LLMModel,
		MaxSteps: cfg.AgentMaxSteps,
		Log:      log,
	}
}

// NewPool builds the background triage worker pool from config.
func NewPool(cfg config.Config, st *store.Store, log *zap.Logger) *worker.Pool {
	return worker.New(st, NewTriager(cfg, st, log), worker.Options{
		Workers:    cfg.TriageWorkers,
		QueueSize:  cfg.TriageQueueSize,
		JobTimeout: cfg.TriageTimeout,
		SweepEvery: cfg.TriageSweepEvery,
	}, log.Named("triage"))
}
