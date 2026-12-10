// Command triage runs the AI triage agent on one ticket against the
// configured model (Ollama by default) and prints the result. Use it to try
// the agent and prompt without the API or worker pool:
//
//	go run ./cmd/triage -ticket 1
//	docker compose exec api /app/triage -ticket 1
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"helpdesk-ai/internal/ai"
	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/db"
	"helpdesk-ai/internal/logger"
	"helpdesk-ai/internal/store"
	"helpdesk-ai/internal/triage"
)

func main() {
	id := flag.Int64("ticket", 0, "ticket id to triage")
	flag.Parse()
	if *id <= 0 {
		fmt.Fprintln(os.Stderr, "usage: triage -ticket <id>")
		os.Exit(2)
	}
	if err := run(*id); err != nil {
		fmt.Fprintln(os.Stderr, "triage:", err)
		os.Exit(1)
	}
}

func run(id int64) error {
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
	tr := &triage.Triager{
		LLM:      ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMTimeout),
		KB:       st,
		Model:    cfg.LLMModel,
		MaxSteps: cfg.AgentMaxSteps,
		Log:      log,
	}
	fmt.Fprintf(os.Stderr, "triaging ticket %d with %s at %s ...\n", id, cfg.LLMModel, cfg.LLMBaseURL)
	start := time.Now()
	res, err := tr.Triage(ctx, triage.Input{TicketID: id, Subject: subject, Body: body})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "done in %s\n", time.Since(start).Round(time.Millisecond))
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}
