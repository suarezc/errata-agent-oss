package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func spanStatus(t *testing.T, c *Core, taskID string) store.TaskStatus {
	t.Helper()
	status, err := c.statusOf(taskID)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func wholeOf(t *testing.T, out string) string {
	t.Helper()
	var answer schema.ReadResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Text
}

func loop(t *testing.T, rules ...model.MockRule) *Core {
	t.Helper()
	return loopWith(t, browser.NewFake(), rules...)
}

func loopWith(t *testing.T, pages *browser.Fake, rules ...model.MockRule) *Core {
	t.Helper()
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	models := model.NewRegistry(nil)
	models.MockRules = append(rules,

		writesRecord(theWrittenOnePager),

		model.MockRule{When: "You are errata-agent", Reply: "Nothing to do here."})
	c := New(db, models, pages)
	t.Cleanup(c.Wait)
	return c
}

func TestATaskDoesNotCloseOverAStepThatIsStillRunning(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book two seats", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	running, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book the seats",
		Brief: "book two seats", Consequential: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(running.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	waiting, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Write it up",
		Brief: "write up the booking", Depends: []string{running.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, task.ID); status != store.TaskOpen {
		t.Fatalf("span = %s — it read over with a step still running", status)
	}

	if err := c.Store.FinishStep(running.ID, store.StepDone, "Booked.", ""); err != nil {
		t.Fatal(err)
	}
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runnableSteps(steps, time.Time{}, 0)) != 1 || runnableSteps(steps, time.Time{}, 0)[0].ID != waiting.ID {
		t.Errorf("runnable = %+v, want the step that was waiting", runnableSteps(steps, time.Time{}, 0))
	}
}

func TestATaskWhoseStepsHaveAllLandedCloses(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the report", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read it", Brief: "read it",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(step.ID, store.StepDone, "Read it.", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, task.ID); status != store.TaskClosed {
		t.Fatalf("span = %s, want it read as over", status)
	}

	if events := taskEvents(t, c, task.ID, EventTaskClosed); len(events) != 0 {
		t.Errorf("task.closed events = %d, want none", len(events))
	}
	row, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != store.TaskOpen || row.ClosedAt != nil {
		t.Errorf("the row says %s / %v — something wrote a lifecycle down",
			row.Status, row.ClosedAt)
	}
}

func oneEvent(t *testing.T, c *Core, taskID, eventType string) store.Event {
	t.Helper()
	events := taskEvents(t, c, taskID, eventType)
	if len(events) != 1 {
		t.Fatalf("%s events = %d, want one", eventType, len(events))
	}
	return events[0]
}
