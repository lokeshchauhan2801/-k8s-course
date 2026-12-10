// Package agent runs a tool-calling loop against a chat model.
//
// Each step sends the conversation and the tool list to the model. If the
// model asks for tools, they run and their results are appended; the loop
// ends when a tool reports it is final (e.g. submit_triage). MaxSteps is the
// safety net that stops a model that keeps calling tools forever.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"helpdesk-ai/internal/ai"
)

// ErrTooManySteps is returned when the model has not finished within MaxSteps.
var ErrTooManySteps = errors.New("agent: too many steps")

// Handler runs a tool. It returns the text to send back to the model and
// whether this call completes the run. A plain error is shown to the model
// (so it can correct itself); wrap with Fatal to abort the run instead.
type Handler func(ctx context.Context, args json.RawMessage) (result string, final bool, err error)

// Tool is a function the model can call.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON schema
	Handler     Handler
}

type fatalError struct{ err error }

func (f fatalError) Error() string { return f.err.Error() }
func (f fatalError) Unwrap() error { return f.err }

// Fatal marks a tool error that should stop the run (e.g. the database is down).
func Fatal(err error) error { return fatalError{err} }

// Agent is a configured tool loop.
type Agent struct {
	LLM         ai.ChatClient
	Model       string
	Tools       []Tool
	MaxSteps    int
	Temperature float64
	// FinishReminder is sent when the model replies with text instead of a
	// tool call, telling it how to finish.
	FinishReminder string
	Log            *zap.Logger
}

// Result describes a finished run.
type Result struct {
	Steps    int
	Messages []ai.Message // full transcript, useful for debugging
}

// Run executes the loop starting from the given messages.
func (a *Agent) Run(ctx context.Context, messages []ai.Message) (Result, error) {
	log := a.Log
	if log == nil {
		log = zap.NewNop()
	}
	maxSteps := a.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 8
	}
	byName := make(map[string]Tool, len(a.Tools))
	specs := make([]ai.Tool, 0, len(a.Tools))
	for _, t := range a.Tools {
		byName[t.Name] = t
		specs = append(specs, ai.Tool{Type: "function", Function: ai.FunctionDef{
			Name: t.Name, Description: t.Description, Parameters: t.Parameters,
		}})
	}
	msgs := append([]ai.Message(nil), messages...)
	temp := a.Temperature

	for step := 1; step <= maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return Result{Steps: step - 1, Messages: msgs}, err
		}
		reply, err := a.LLM.Chat(ctx, ai.ChatRequest{Model: a.Model, Messages: msgs, Tools: specs, Temperature: &temp})
		if err != nil {
			return Result{Steps: step, Messages: msgs}, err
		}
		reply.Role = "assistant"
		msgs = append(msgs, reply)

		if len(reply.ToolCalls) == 0 {
			log.Debug("agent: text reply without tool call", zap.Int("step", step))
			reminder := a.FinishReminder
			if reminder == "" {
				reminder = "Please continue by calling one of the available tools."
			}
			msgs = append(msgs, ai.Message{Role: "user", Content: reminder})
			continue
		}

		for _, call := range reply.ToolCalls {
			tool, ok := byName[call.Function.Name]
			var out string
			var final bool
			if !ok {
				out = fmt.Sprintf("error: unknown tool %q", call.Function.Name)
			} else {
				args := json.RawMessage(call.Function.Arguments)
				if len(args) == 0 {
					args = json.RawMessage("{}")
				}
				out, final, err = tool.Handler(ctx, args)
				var fe fatalError
				if errors.As(err, &fe) {
					return Result{Steps: step, Messages: msgs}, fe.err
				}
				if err != nil {
					out = "error: " + err.Error()
				}
			}
			log.Debug("agent: tool call", zap.Int("step", step), zap.String("tool", call.Function.Name),
				zap.Bool("final", final), zap.Bool("error", err != nil))
			msgs = append(msgs, ai.Message{Role: "tool", ToolCallID: call.ID, Name: call.Function.Name, Content: out})
			if final {
				return Result{Steps: step, Messages: msgs}, nil
			}
		}
	}
	return Result{Steps: maxSteps, Messages: msgs}, ErrTooManySteps
}
