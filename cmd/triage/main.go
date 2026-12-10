// Command triage runs the AI triage agent on one ticket against the
// configured model (Ollama by default) and prints the result. Use it to try
// the agent and prompt without the API or worker pool:
//
//	go run ./cmd/triage -ticket 1          # print the result only
//	go run ./cmd/triage -ticket 1 -save    # store it as a pending AI draft
//	docker compose exec api /app/triage -ticket 1
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"helpdesk-ai/internal/app"
	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/db"
	"helpdesk-ai/internal/logger"
	"helpdesk-ai/internal/store"
	"helpdesk-ai/internal/triage"
	"helpdesk-ai/internal/worker"
)

func main() {
	id := flag.Int64("ticket", 0, "ticket id to triage")
	save := flag.Bool("save", false, "save the result as a pending AI draft (same path as the worker)")
	flag.Parse()
	if *id <= 0 {
		fmt.Fprintln(os.Stderr, "usage: triage -ticket <id> [-save]")
		os.Exit(2)
	}
	if err := run(*id, *save); err != nil {
		fmt.Fprintln(os.Stderr, "triage:", err)
		os.Exit(1)
	}
}

func run(id int64, save bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log, err := logger.New(cfg.Env, cfg.LogLevel)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, cfg.TriageTimeout)
	defer cancel()

	pool, err := db.Open(ctx, cfg.DatabaseURL, nil)
	if err != nil {
		return err
	}
	defer pool.Close()
	st := store.New(pool)

	subject, body, err := st.TicketConversation(ctx, id)
	if err != nil {
		return fmt.Errorf("load ticket %d: %w", id, err)
	}
	tr := app.NewTriager(cfg, st, log)
	fmt.Fprintf(os.Stderr, "triaging ticket %d with %s at %s ...\n", id, cfg.LLMModel, cfg.LLMBaseURL)
	start := time.Now()

	if save {
		// Same code path as the background worker: claim, run, save draft.
		if err := st.RequeueTriage(ctx, id); err != nil && !errors.Is(err, store.ErrConflict) {
			return err
		}
		worker.New(st, tr, worker.Options{JobTimeout: cfg.TriageTimeout}, log).Process(ctx, id)
		t, err := st.TicketByID(ctx, id)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "done in %s: triage_status=%s\n", time.Since(start).Round(time.Millisecond), t.TriageStatus)
		if t.TriageError != nil {
			return errors.New(*t.TriageError)
		}
		drafts, _, err := st.ListDrafts(ctx, "pending", id, 1, 0)
		if err != nil || len(drafts) == 0 {
			return fmt.Errorf("no pending draft saved (err=%v)", err)
		}
		return printJSON(drafts[0])
	}

	res, err := tr.Triage(ctx, triage.Input{TicketID: id, Subject: subject, Body: body})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "done in %s\n", time.Since(start).Round(time.Millisecond))
	return printJSON(res)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
