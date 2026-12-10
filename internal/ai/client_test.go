package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatSendsToolsAndParsesToolCalls(t *testing.T) {
	var got ChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if h := r.Header.Get("Authorization"); h != "Bearer secret" {
			t.Errorf("Authorization = %q", h)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		// Ollama-style response: null content, tool call without id.
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":null,
			"tool_calls":[{"function":{"name":"search_kb","arguments":"{\"query\":\"refund\"}"}}]},
			"finish_reason":"tool_calls"}]}`)
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/v1", "secret", 5*time.Second)
	temp := 0.1
	msg, err := c.Chat(context.Background(), ChatRequest{
		Model:       "llama3.1:8b",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		Tools:       []Tool{{Type: "function", Function: FunctionDef{Name: "search_kb", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		Temperature: &temp,
		Stream:      true, // must be forced off
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "llama3.1:8b" || len(got.Tools) != 1 || got.Tools[0].Function.Name != "search_kb" || got.Stream {
		t.Fatalf("request = %+v", got)
	}
	if msg.Role != "assistant" || len(msg.ToolCalls) != 1 {
		t.Fatalf("msg = %+v", msg)
	}
	tc := msg.ToolCalls[0]
	if tc.ID == "" || tc.Type != "function" || tc.Function.Name != "search_kb" || tc.Function.Arguments != `{"query":"refund"}` {
		t.Fatalf("tool call = %+v", tc)
	}
}

func TestChatNoAPIKeyHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("Authorization should not be sent without a key")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"hello"}}]}`)
	}))
	defer srv.Close()
	msg, err := NewClient(srv.URL, "", time.Second).Chat(context.Background(), ChatRequest{Model: "m"})
	if err != nil || msg.Content != "hello" || msg.Role != "assistant" {
		t.Fatalf("msg=%+v err=%v", msg, err)
	}
}

func TestChatErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"model not found", 404, `{"error":{"message":"model \"llama3.1:8b\" not found, try pulling it first"}}`, `llm status 404: model "llama3.1:8b" not found`},
		{"string error", 401, `{"error":"invalid api key"}`, "llm status 401: invalid api key"},
		{"plain text", 500, `boom`, "llm status 500: boom"},
		{"no choices", 200, `{"choices":[]}`, "no choices"},
		{"bad json", 200, `{nope`, "llm decode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			}))
			defer srv.Close()
			_, err := NewClient(srv.URL, "", time.Second).Chat(context.Background(), ChatRequest{Model: "m"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want containing %q", err, c.want)
			}
			if c.status != 200 {
				var se *StatusError
				if !errors.As(err, &se) || se.Status != c.status {
					t.Fatalf("not a StatusError: %v", err)
				}
			}
		})
	}
}

func TestChatConnectionRefused(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := NewClient(url, "", time.Second).Chat(context.Background(), ChatRequest{Model: "m"})
	if err == nil || !strings.Contains(err.Error(), "llm request") {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorTextTruncates(t *testing.T) {
	if got := errorText([]byte(strings.Repeat("x", 600))); len(got) != 500 {
		t.Fatalf("len = %d", len(got))
	}
}
