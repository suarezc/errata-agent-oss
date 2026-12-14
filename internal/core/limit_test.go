package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func searchesForever() model.MockRule {
	return model.MockRule{
		When: "You are errata-agent",
		Call: model.Calls("search_record", `{"query":"the report","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}
}

func stoppedByLimit(t *testing.T, c *Core, taskID, setting string, calls int64) {
	t.Helper()
	c.Wait()
	event, err := c.Store.FirstEventOfType(taskID, EventTaskOverLimit)
	if err != nil {
		t.Fatalf("no %s event was written: %v", EventTaskOverLimit, err)
	}
	if got := string(event.Payload); !strings.Contains(got, setting) {
		t.Errorf("the event names %s, want %s", got, setting)
	}
	if _, made, _ := c.Store.TaskSpend(taskID); made != calls {
		t.Errorf("the task made %d model calls, want %d", made, calls)
	}
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := c.openness(task); err != nil || status == store.TaskOpen {
		t.Errorf("the task is still open after the limit stopped it (err %v)", err)
	}
}

func TestATaskStopsWhenItReachesItsModelCallLimit(t *testing.T) {
	t.Setenv(EnvTaskModelCalls, "3")
	c := loop(t, searchesForever())
	task, err := c.Store.CreateTask("read the report", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	stoppedByLimit(t, c, task.ID, EnvTaskModelCalls, 3)
}

func TestATaskStopsWhenItReachesItsTokenLimit(t *testing.T) {
	t.Setenv(EnvTaskTokens, "20")
	c := loop(t, searchesForever())
	task, err := c.Store.CreateTask("read the report", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	stoppedByLimit(t, c, task.ID, EnvTaskTokens, 1)
}

func TestATaskWithNoLimitSetIsNotStopped(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the report", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if c.overLimit(task.ID) {
		t.Error("a task was reported over a limit that is not set")
	}
}
