package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"helpdesk-ai/internal/ai"
	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/config"
	"helpdesk-ai/internal/testutil"
)

// fakeOpenAI is an OpenAI-compatible server that behaves like a well-behaved
// tool-calling model: search first, then submit.
func fakeOpenAI(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ai.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Tools) != 3 {
			http.Error(w, `{"error":{"message":"bad request"}}`, http.StatusBadRequest)
			return
		}
		searched := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				searched = true
			}
		}
		call := ai.ToolCall{ID: "c1", Type: "function", Function: ai.FunctionCall{Name: "search_kb", Arguments: `{"query":"password"}`}}
		if searched {
			call.Function = ai.FunctionCall{Name: "submit_triage", Arguments: `{"category":"account","priority":"normal",
				"summary":"Customer forgot password","reply_draft":"Use the Forgot password link on the sign-in page."}`}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"message": ai.Message{Role: "assistant", ToolCalls: []ai.ToolCall{call}}, "finish_reason": "tool_calls"}}})
	}))
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func call(t *testing.T, method, url, token string, body any, out any) int {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

// TestRunEndToEnd boots the real application (DB, migrations, admin seed,
// worker pool, HTTP server, real ai.Client against a fake OpenAI server),
// raises a ticket, waits for the draft, approves it, then shuts down.
func TestRunEndToEnd(t *testing.T) {
	auth.BcryptCost = bcrypt.MinCost
	llm := fakeOpenAI(t)
	defer llm.Close()

	t.Setenv("DATABASE_URL", testutil.NewDatabaseURL(t))
	t.Setenv("HTTP_ADDR", freeAddr(t))
	t.Setenv("ADMIN_EMAIL", "root@test.local")
	t.Setenv("ADMIN_PASSWORD", "root-password")
	t.Setenv("LLM_BASE_URL", llm.URL)
	t.Setenv("TRIAGE_SWEEP_INTERVAL", "100ms")
	t.Setenv("RATE_LIMIT_RPS", "1000")
	t.Setenv("RATE_LIMIT_BURST", "1000")
	t.Setenv("AUTH_RATE_LIMIT_PER_MIN", "1000")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + cfg.HTTPAddr

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, zap.NewNop()) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := http.Get(base + "/readyz")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}

	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if s := call(t, "POST", base+"/auth/login", "", map[string]string{"email": "root@test.local", "password": "root-password"}, &tok); s != 200 {
		t.Fatalf("admin login = %d", s)
	}
	admin := tok.AccessToken
	if s := call(t, "POST", base+"/auth/register", "", map[string]string{"email": "c@example.com", "password": "password123", "name": "C"}, &tok); s != 201 {
		t.Fatalf("register = %d", s)
	}
	cust := tok.AccessToken
	var ticket struct {
		Ticket struct{ ID int64 } `json:"ticket"`
	}
	if s := call(t, "POST", base+"/tickets", cust, map[string]string{"subject": "Forgot password", "body": "help"}, &ticket); s != 201 {
		t.Fatalf("create ticket = %d", s)
	}

	var drafts struct {
		Items []struct {
			ID   int64
			Body string
		}
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		call(t, "GET", fmt.Sprintf("%s/drafts?ticket_id=%d", base, ticket.Ticket.ID), admin, nil, &drafts)
		if len(drafts.Items) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no draft appeared")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(drafts.Items[0].Body, "Forgot password") {
		t.Fatalf("draft = %+v", drafts)
	}
	var approved struct {
		Ticket struct{ Status string } `json:"ticket"`
	}
	if s := call(t, "POST", fmt.Sprintf("%s/drafts/%d/approve", base, drafts.Items[0].ID), admin, nil, &approved); s != 200 || approved.Ticket.Status != "waiting_customer" {
		t.Fatalf("approve = %d %+v", s, approved)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown hung")
	}
}

func TestRunFailsOnBadDatabase(t *testing.T) {
	cfg := config.Config{DatabaseURL: "not a url ::"}
	if err := Run(context.Background(), cfg, zap.NewNop()); err == nil {
		t.Fatal("expected error")
	}
}
