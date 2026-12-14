package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func TestTheLoopDismissesAStandingWorkerAndTheSpanIsOver(t *testing.T) {
	const stopped = "The order form is filled in and the quantity is set."
	fake := browser.NewFake()
	c := loopWith(t, fake,
		model.MockRule{When: "read the order page", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"The order page","brief":"read supplier.example/order"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "On it."},
		model.MockRule{When: "parked acts=", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		model.MockRule{When: `name="dismiss"`, Times: 1, Call: tellCall(stopped)},
		model.MockRule{When: `name="dismiss"`, Times: 1, Reply: ""},

		model.MockRule{When: "<brief>\nThe order page", Unless: `name="browser_open"`,
			Times: 1, Call: model.Calls("browser_open",
				`{"url":"https://supplier.example/order","why":"the order form"}`)},
		model.MockRule{When: `name="browser_open"`, Times: 1, Reply: stopped},
	)
	span, err := c.Store.CreateTask("read the order page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the loop to let the worker go", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepDone
	})
	c.Wait()

	after, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after.ResultDetail, Dismissed) {
		t.Errorf("result detail = %q — it does not say what ended the worker",
			after.ResultDetail)
	}
	if !strings.Contains(after.Summary, "quantity is set") {
		t.Errorf("the dismissed step lost its last word: %q", after.Summary)
	}
	if !recorded(t, c, EventWorkerDismissed) {
		t.Error("nothing on the record says the worker was dismissed")
	}
	if !recorded(t, c, runner.EventBrowserYielded) {
		t.Error("the page the worker was holding was never given up")
	}
	if status := spanStatus(t, c, span.ID); status != store.TaskClosed {
		t.Fatalf("span = %s once nothing was left standing under it", status)
	}
	if c.Steer(worker.ID, "carry on") {
		t.Error("a dismissed worker was steered")
	}
	if answer := dismissAnswer(t, c, span.ID); !strings.Contains(answer, `"status":"ok"`) {
		t.Errorf("the loop was answered %q", answer)
	}
}

func TestDismissingARunningWorkerStopsItWhereItIs(t *testing.T) {
	held := make(chan struct{})
	fake := browser.NewFake()
	c := loopWith(t, fake,
		model.MockRule{When: "read the order page", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"The order page","brief":"read supplier.example/order"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "On it."},
		model.MockRule{When: "<brief>\nThe order page", Unless: `name="browser_open"`,
			Times: 1, Call: model.Calls("browser_open",
				`{"url":"https://supplier.example/order","why":"the order form"}`)},

		model.MockRule{When: `name="browser_open"`, Hold: held,
			Reply: "The order is placed."},
	)
	span, err := c.Store.CreateTask("read the order page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to have a page open", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepClaimed && len(fake.Sessions()) == 1
	})

	stopped, err := c.Dismiss(context.Background(), worker.ID)
	if err != nil || !stopped {
		t.Fatalf("dismiss = %v (%v) on a worker that was running", stopped, err)
	}
	mid, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mid.Status != store.StepDone {
		t.Fatalf("the step is %s — the dismissal waited for a report", mid.Status)
	}
	if c.Steer(worker.ID, "carry on") {
		t.Error("a dismissed worker was steered")
	}

	close(held)
	c.Wait()

	after, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.StepDone {
		t.Fatalf("the run that was stopped landed as %s", after.Status)
	}
	if !strings.Contains(after.ResultDetail, Dismissed) {
		t.Errorf("result detail = %q", after.ResultDetail)
	}
	if _, holding := runner.Kept(after); holding {
		t.Error("the dismissed worker is still holding a page")
	}
	if !recorded(t, c, runner.EventBrowserWarmed) {
		t.Error("the page the stopped run had is not on the record as given up")
	}
	if !recorded(t, c, EventWorkerDismissed) {
		t.Error("nothing on the record says the worker was dismissed")
	}
}

func TestDismissingAnIdNothingRunsUnderChangesNothing(t *testing.T) {
	c := loop(t)
	_, step := aParkedWorker(t, c, "halfway through the checkout")

	stopped, err := c.Dismiss(context.Background(), "step-01NOTHINGHEREATALL0000")
	if stopped || err != nil {
		t.Fatalf("dismiss = %v (%v) for an id nothing runs under", stopped, err)
	}
	standing, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if standing.Status != store.StepParked {
		t.Fatalf("the worker that was not named is %s", standing.Status)
	}
	if recorded(t, c, EventWorkerDismissed) {
		t.Error("a dismissal nobody could carry out was written down")
	}

	if stopped, err := c.Dismiss(context.Background(), step.ID); !stopped || err != nil {
		t.Fatalf("dismiss = %v (%v) on the standing worker", stopped, err)
	}
	if again, err := c.Dismiss(context.Background(), step.ID); again || err != nil {
		t.Errorf("dismiss = %v (%v) on a worker that had already landed", again, err)
	}
}

func TestTheLoopIsToldWhenTheIdItDismissedIsNobody(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "let the worker go", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool,
				`{"worker":"step-01NOTHINGHEREATALL0000"}`)},
		model.MockRule{When: `name="dismiss"`, Times: 1, Reply: "There was no such worker."},
	)
	span, err := c.Store.CreateTask("let the worker go", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	answer := dismissAnswer(t, c, span.ID)
	if !strings.Contains(answer, `"status":"refused"`) ||
		!strings.Contains(answer, schema.ReasonNoSuchWorker) {
		t.Errorf("the loop was answered %q", answer)
	}
}

func dismissAnswer(t *testing.T, c *Core, spanID string) string {
	t.Helper()
	steps, err := c.Store.ListSteps(spanID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		turns, err := turnlog.Read(c.Store.DataDir(), step.LogPath)
		if err != nil {
			continue
		}
		for _, turn := range turns {
			if turn.ToolName == schema.DismissTool {
				return turn.ToolOutput
			}
		}
	}
	t.Fatalf("no %s call on the record of %s", schema.DismissTool, spanID)
	return ""
}
