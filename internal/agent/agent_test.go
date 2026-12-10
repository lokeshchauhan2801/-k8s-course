package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"helpdesk-ai/internal/ai"
	"helpdesk-ai/internal/ai/aitest"
)

func echoTool(calls *int) Tool {
	return Tool{
		Name: "echo", Parameters: json.RawMessage(`{"type":"object"}`),
		Handler: func(_ context.Context, args json.RawMessage) (string, bool, error) {
			*calls++
			return "echo:" + string(args), false, nil
		},
	}
}

func finishTool() Tool {
	return Tool{
		Name: "finish", Parameters: json.RawMessage(`{"type":"object"}`),
		Handler: func(_ context.Context, args json.RawMessage) (string, bool, error) {
			var a struct{ OK bool }
			_ = json.Unmarshal(args, &a)
			if !a.OK {
				return "", false, errors.New("ok must be true")
			}
			return "done", true, nil
		},
	}
}

func TestRunFinishes(t *testing.T) {
	var echoes int
	llm := &aitest.ScriptedLLM{Steps: []aitest.Step{
		aitest.CallTool("echo", map[string]string{"x": "1"}),
		aitest.CallTool("finish", map[string]bool{"OK": true}),
	}}
	a := &Agent{LLM: llm, Model: "m", Tools: []Tool{echoTool(&echoes), finishTool()}, MaxSteps: 5}
	res, err := a.Run(context.Background(), []ai.Message{{Role: "user", Content: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Steps != 2 || echoes != 1 {
		t.Fatalf("steps=%d echoes=%d", res.Steps, echoes)
	}
	// Tools are sent with every request, and the tool result is fed back.
	if len(llm.Requests[0].Tools) != 2 || llm.Requests[0].Model != "m" {
		t.Fatalf("request = %+v", llm.Requests[0])
	}
	if got := aitest.LastToolResult(llm.Requests[1]); got != `echo:{"x":"1"}` {
		t.Fatalf("tool result = %q", got)
	}
}

func TestToolErrorsAreShownToModel(t *testing.T) {
	llm := &aitest.ScriptedLLM{Steps: []aitest.Step{
		aitest.CallTool("finish", map[string]bool{"OK": false}),
		aitest.CallTool("nope", nil),
		aitest.CallTool("finish", map[string]bool{"OK": true}),
	}}
	a := &Agent{LLM: llm, Tools: []Tool{finishTool()}, MaxSteps: 5}
	if _, err := a.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := aitest.LastToolResult(llm.Requests[1]); got != "error: ok must be true" {
		t.Fatalf("got %q", got)
	}
	if got := aitest.LastToolResult(llm.Requests[2]); !strings.Contains(got, `unknown tool "nope"`) {
		t.Fatalf("got %q", got)
	}
}

func TestTextReplyGetsReminder(t *testing.T) {
	llm := &aitest.ScriptedLLM{Steps: []aitest.Step{
		aitest.Say("I think it's billing."),
		aitest.CallTool("finish", map[string]bool{"OK": true}),
	}}
	a := &Agent{LLM: llm, Tools: []Tool{finishTool()}, MaxSteps: 3, FinishReminder: "call finish"}
	res, err := a.Run(context.Background(), nil)
	if err != nil || res.Steps != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	last := llm.Requests[1].Messages[len(llm.Requests[1].Messages)-1]
	if last.Role != "user" || last.Content != "call finish" {
		t.Fatalf("reminder = %+v", last)
	}
}

func TestRunawayLoopStops(t *testing.T) {
	var echoes int
	llm := &aitest.ScriptedLLM{Fallback: aitest.CallTool("echo", map[string]string{})}
	a := &Agent{LLM: llm, Tools: []Tool{echoTool(&echoes)}, MaxSteps: 4}
	res, err := a.Run(context.Background(), nil)
	if !errors.Is(err, ErrTooManySteps) {
		t.Fatalf("err = %v", err)
	}
	if llm.Calls() != 4 || echoes != 4 || res.Steps != 4 {
		t.Fatalf("calls=%d echoes=%d steps=%d", llm.Calls(), echoes, res.Steps)
	}
}

func TestDefaultMaxSteps(t *testing.T) {
	llm := &aitest.ScriptedLLM{Fallback: aitest.Say("hmm")}
	_, err := (&Agent{LLM: llm}).Run(context.Background(), nil)
	if !errors.Is(err, ErrTooManySteps) || llm.Calls() != 8 {
		t.Fatalf("err=%v calls=%d", err, llm.Calls())
	}
}

func TestFatalToolErrorAborts(t *testing.T) {
	boom := errors.New("db down")
	tool := Tool{Name: "t", Handler: func(context.Context, json.RawMessage) (string, bool, error) {
		return "", false, Fatal(boom)
	}}
	llm := &aitest.ScriptedLLM{Steps: []aitest.Step{func(ai.ChatRequest) (ai.Message, error) {
		// Empty arguments are normalised to {}.
		return ai.Message{ToolCalls: []ai.ToolCall{{ID: "1", Function: ai.FunctionCall{Name: "t"}}}}, nil
	}}}
	_, err := (&Agent{LLM: llm, Tools: []Tool{tool}}).Run(context.Background(), nil)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if Fatal(boom).Error() != "db down" {
		t.Fatal("Fatal message")
	}
}

func TestLLMErrorAndCancel(t *testing.T) {
	boom := errors.New("llm status 500: boom")
	llm := &aitest.ScriptedLLM{Steps: []aitest.Step{aitest.Fail(boom)}}
	if _, err := (&Agent{LLM: llm}).Run(context.Background(), nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&Agent{LLM: &aitest.ScriptedLLM{}}).Run(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
