// Package aitest provides a scripted fake chat model for tests, so the agent
// can be tested deterministically without calling a real LLM.
package aitest

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"helpdesk-ai/internal/ai"
)

// Step produces the model's reply for one turn. It sees the request so a
// test can assert on what the agent sent (e.g. a tool error message).
type Step func(req ai.ChatRequest) (ai.Message, error)

// ScriptedLLM replies with each Step in order. When the script runs out it
// repeats Fallback if set, otherwise it returns an error.
type ScriptedLLM struct {
	mu       sync.Mutex
	Steps    []Step
	Fallback Step
	Requests []ai.ChatRequest
}

// Chat implements ai.ChatClient.
func (s *ScriptedLLM) Chat(ctx context.Context, req ai.ChatRequest) (ai.Message, error) {
	if err := ctx.Err(); err != nil {
		return ai.Message{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := req
	cp.Messages = append([]ai.Message(nil), req.Messages...)
	s.Requests = append(s.Requests, cp)
	i := len(s.Requests) - 1
	if i < len(s.Steps) {
		return s.Steps[i](req)
	}
	if s.Fallback != nil {
		return s.Fallback(req)
	}
	return ai.Message{}, fmt.Errorf("aitest: script exhausted after %d calls", len(s.Steps))
}

// Calls returns how many requests were made.
func (s *ScriptedLLM) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Requests)
}

// CallTool is a step where the model calls one tool with args.
func CallTool(name string, args any) Step {
	return func(ai.ChatRequest) (ai.Message, error) {
		b, err := json.Marshal(args)
		if err != nil {
			return ai.Message{}, err
		}
		return ai.Message{Role: "assistant", ToolCalls: []ai.ToolCall{{
			ID: "call_" + name, Type: "function",
			Function: ai.FunctionCall{Name: name, Arguments: string(b)},
		}}}, nil
	}
}

// Say is a step where the model answers with text and no tool call.
func Say(text string) Step {
	return func(ai.ChatRequest) (ai.Message, error) {
		return ai.Message{Role: "assistant", Content: text}, nil
	}
}

// Fail is a step where the model call errors.
func Fail(err error) Step {
	return func(ai.ChatRequest) (ai.Message, error) { return ai.Message{}, err }
}

// LastToolResult returns the content of the last tool message in req.
func LastToolResult(req ai.ChatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "tool" {
			return req.Messages[i].Content
		}
	}
	return ""
}
