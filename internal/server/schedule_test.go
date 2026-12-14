package server

import (
	"net/http"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func TestATaskAskedForALaterMomentIsScheduledAndNotStarted(t *testing.T) {

	c := newClient(t, model.MockRule{When: workerMarker, Reply: "Nothing to do yet."})

	moment := time.Now().Add(time.Hour).Format(time.RFC3339)
	var task store.Task
	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": "two tickets the moment they go on sale", "notBefore": moment,
	}, http.StatusOK, &task)

	if task.Status != store.TaskScheduled {
		t.Fatalf("status = %s, want scheduled", task.Status)
	}
	if task.NotBefore == nil {
		t.Fatal("the moment did not survive the route")
	}
	c.core.Wait()
	steps, err := c.store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Errorf("a scheduled task was planned by the route: %+v", steps)
	}

	var thread struct {
		Task store.Task `json:"task"`
	}
	c.do(http.MethodGet, "/tasks/"+task.ID, nil, http.StatusOK, &thread)
	if thread.Task.NotBefore == nil || thread.Task.Status != store.TaskOpen {
		t.Errorf("thread task = %+v", thread.Task)
	}

	if row, err := c.store.GetTask(task.ID); err != nil ||
		row.Status != store.TaskScheduled {
		t.Errorf("the row's own column = %+v (%v)", row, err)
	}

	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": "two tickets", "notBefore": "next tuesday",
	}, http.StatusBadRequest, nil)
}
