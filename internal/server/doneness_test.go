package server

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const reviewBrief = "get the supplier order ready"

const stillUnadded = "Added 7 of the 24 places. Eligible places still unadded: 17."

const doneFinish = "The order form is filled in and the quantity is set."

func TestAReportOfWorkRemainingLandsAsTheRunWroteIt(t *testing.T) {
	c := newClient(t, append(spawns("The order form", reviewBrief),
		model.MockRule{When: "<brief>\nThe order form", Unless: `name="browser_open"`,
			Times: 1,
			Call:  model.Calls("browser_open", `{"url": "https://supplier.example/order", "why": "the page"}`)},
		model.MockRule{When: `name="browser_open"`, Times: 1, Reply: stillUnadded},

		model.MockRule{When: "still unadded", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		model.MockRule{When: "still unadded", Times: 1, Reply: stillUnadded},
	)...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	task := c.ingest(reviewBrief)
	thread := c.waitFor(task.ID, "the worker to land as it was written",
		func(th core.Thread) bool { return hiredOne(th, store.StepDone) })
	step := hired(t, thread)

	if !strings.Contains(step.Summary, "still unadded: 17") {
		t.Errorf("summary = %q, want the worker's own words", step.Summary)
	}

	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Kind == turnlog.KindModel && turn.Seat != turnlog.SeatWorker {
			t.Errorf("a %s turn read the ending: %q", turn.Seat, turn.RawReply)
		}
	}

	if actions := fake.Sessions()[0].Actions(); len(actions) != 1 {
		t.Errorf("actions = %v, want the one opening", actions)
	}
}

func TestASpanOfOneRunCostsNothingAboveTheWork(t *testing.T) {
	c := newClient(t,

		telling(workerMarker, doneFinish)[0],
		telling(workerMarker, doneFinish)[1],
	)
	c.core.Runner.Browser = browser.NewFake()

	task := c.ingest(reviewBrief)
	thread, step := oneStep(t, c, task.ID, "the task to close on one landing",
		func(th core.Thread) bool {
			return th.Task.Status == store.TaskClosed
		})

	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Kind == turnlog.KindModel &&
			turn.Seat != turnlog.SeatWorker && turn.Seat != turnlog.SeatAgent {
			t.Errorf("a %s turn ran over the landing: %q", turn.Seat, turn.RawReply)
		}
	}

	closed := 0
	for _, turn := range c.turns("/tasks/" + task.ID + "/turns") {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		if strings.Contains(turn.Prompt, "Write the reply to the ask") {
			closed++
		}
	}
	if closed != 0 {
		t.Errorf("closing turns = %d — the report of a one-step task is the answer", closed)
	}
	if answer, _ := core.Answer(c.core.Store, task.ID); answer != doneFinish {
		t.Errorf("the answer = %q, want the run's own words", answer)
	}

	above := 0
	for _, e := range thread.Events {
		if e.Type != runner.EventRequestCompleted {
			continue
		}
		if strings.Contains(string(e.Payload), `"role":"`+turnlog.SeatWriter+`"`) {
			above++
		}
	}
	if above != 0 {
		t.Errorf("writer calls on a landed span = %d, want none", above)
	}
}

func oneStep(t *testing.T, c *client, taskID, what string,
	ok func(core.Thread) bool) (core.Thread, store.Step) {

	t.Helper()
	thread := c.waitFor(taskID, what, ok)
	if len(thread.Steps) == 0 {
		t.Fatalf("steps = %+v", thread.Steps)
	}
	return thread, thread.Steps[0]
}
