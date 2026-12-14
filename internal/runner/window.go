package runner

import (
	"context"
	"encoding/json"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

type stepFailure struct {
	Class   string
	Rule    string
	Summary string

	// Parks is the report of a worker parked by this failure.
	Parks string
}

type toolOutput struct {
	Output string

	Recorded string

	Asked string

	// Parks is the report of a worker that stops and parks after this call.
	Parks string

	Line int
}

func (o toolOutput) recorded() string {
	if o.Recorded != "" {
		return o.Recorded
	}
	return o.Output
}

func argumentsOf(call model.FunctionCall) string {
	args := string(call.Arguments)
	if args == "" {
		return "{}"
	}
	return args
}

func jsonArgs(values map[string]any) json.RawMessage {
	encoded, err := json.Marshal(values)
	if err != nil {
		return json.RawMessage("{}")
	}
	return encoded
}

func clipRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n || n <= 1 {
		return text
	}
	return string(runes[:n-1]) + "…"
}

func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
}

func ids(task, step string) store.EventIDs {
	return store.EventIDs{TaskID: task, StepID: step}
}
