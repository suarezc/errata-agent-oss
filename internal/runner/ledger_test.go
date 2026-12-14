package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestAWorkerHoldsNoLedgerOnItsRun(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Get the order ready", Brief: "order 40 units",
		Meta: map[string]any{MetaSpawned: true},
	})
	s.seat = schema.Worker
	kit := s.teller(t)
	if kit.seat != schema.Worker {
		t.Fatalf("a spawned step's seat is %v", kit.seat)
	}
	out, _, failure := kit.run(t.Context(), model.FunctionCall{
		Name: schema.OweTool,
		Arguments: json.RawMessage(`{"entry":null,"title":"Get the order in",` +
			`"description":"asked for it","status":null,"holder":"you",` +
			`"blocked_by":null,"anchor":null}`),
	})
	if failure != nil {
		t.Fatalf("the call failed the step: %+v", failure)
	}
	if !strings.Contains(out.Output, `there is no tool called "owe"`) {
		t.Errorf("a worker calling owe was answered %q", out.Output)
	}

	if !strings.Contains(out.Output, schema.BrowserOpenTool) {
		t.Errorf("the refusal did not list the worker's own table: %q", out.Output)
	}

	for _, def := range SeatDefs(schema.Worker) {
		if def.Name == schema.OweTool || def.Name == schema.SettleTool {
			t.Errorf("a worker is offered %s", def.Name)
		}
	}
}
