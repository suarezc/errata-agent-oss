package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestAWorkerAsksThroughTheLoopAndCarriesOnWithTheAnswer(t *testing.T) {
	c := loop(t,

		model.MockRule{When: "sign me in", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Sign in","brief":"sign in at rooms.example"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1,
			Reply: "Signing you in now."},

		model.MockRule{When: "<brief>\nSign in", Times: 1,
			Call: model.Calls(schema.AskTool,
				`{"question":"The site texted you a six-digit code. What is it?"}`)},

		model.MockRule{When: `waiting="yes"`, Times: 1,
			Call: model.Calls(schema.SteerTool, `{"worker":"{{worker}}","text":"449201"}`)},
		model.MockRule{When: `"carried_on"`, Times: 1,
			Reply: "Passed it on."},

		model.MockRule{When: `"words":"449201"`, Times: 1,
			Reply: "Signed in with 449201."},
	)
	span, err := c.Store.CreateTask("sign me in at rooms.example", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}

	worker := waitForWorker(t, c, span.ID)

	waitUntil(t, "the worker to stop on the owner's answer", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepParked
	})
	if c.Runner.Relay.Waiting(worker.ID) {
		t.Error("the relay still holds a waiter for a worker that was answered")
	}

	if !recorded(t, c, "worker.steered") {
		t.Error("nothing on the record says the loop answered it")
	}
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step.Summary, "449201") {
		t.Errorf("the worker landed on %q — it did not carry the owner's words",
			step.Summary)
	}
}

func waitForWorker(t *testing.T, c *Core, spanID string) store.Step {
	t.Helper()
	var found store.Step
	waitUntil(t, "the loop to spawn a worker", func() bool {
		steps, err := c.Store.ListSteps(spanID)
		if err != nil {
			return false
		}
		for _, step := range steps {
			if spawned, _ := step.Meta["spawned"].(bool); spawned {
				found = step
				return true
			}
		}
		return false
	})
	return found
}

func recorded(t *testing.T, c *Core, want string) bool {
	t.Helper()
	spans, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, span := range spans {
		events, err := c.Store.EventsForTask(span.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.Type == want {
				return true
			}
		}
	}
	return false
}

func TestAWorkerThatIsWorkingReadsASteerOnItsNextTurn(t *testing.T) {

	working := make(chan struct{})
	c := loop(t,
		model.MockRule{When: "book me a room", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Book a room","brief":"book the garden-side room"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1,
			Reply: "Looking now."},

		model.MockRule{When: "<brief>\nBook a room", Times: 1, Hold: working,
			Call: model.Calls(schema.SearchRecord,
				`{"query":"the garden-side room","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},

		model.MockRule{When: "make it the street-side one", Times: 1,
			Call: model.Calls(schema.SteerTool,
				`{"worker":"{{worker}}","text":"make it the street-side room instead"}`)},
		model.MockRule{When: `"next_turn"`, Times: 1,
			Reply: "Told it."},

		model.MockRule{When: "the street-side room instead", Times: 1,
			Reply: "Booked the street-side room."},
	)
	span, err := c.Store.CreateTask("book me a room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)

	c.appendItem(c.loopChannel(), prompts.WorkerSaid(worker.ID, 1, "Looking at rooms."), "")
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"make it the street-side one"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the loop to steer the worker", func() bool {
		return recorded(t, c, "worker.steered")
	})
	close(working)

	waitUntil(t, "the worker to land on the correction", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepParked
	})
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step.Summary, "street-side") {
		t.Errorf("the worker landed on %q — it never read the correction", step.Summary)
	}
}
