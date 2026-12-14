package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func waitingOnTask(t *testing.T, c *Core, awaited, goal string) store.Task {
	t.Helper()
	task, err := c.Store.AddTask(store.TaskInput{
		Goal: goal, Status: store.TaskScheduled, AfterTaskID: awaited,
	})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func startedAfter(t *testing.T, c *Core, taskID string) map[string]any {
	t.Helper()
	events := taskEvents(t, c, taskID, EventTaskStarted)
	if len(events) != 1 {
		t.Fatalf("%s events for %s = %d, want one", EventTaskStarted, taskID, len(events))
	}
	payload := map[string]any{}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestTheAwaitedTaskClosingStartsTheOneWaitingOnIt(t *testing.T) {
	c := loop(t)
	booking, err := c.Store.CreateTask("book the four Japan stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: booking.ID, Kind: store.KindWorker, Title: "Book them",
		Brief: "book the stays",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(step.ID, store.StepDone, "All four booked.", ""); err != nil {
		t.Fatal(err)
	}
	wanderlog := waitingOnTask(t, c, booking.ID, "add all of it to Wanderlog")

	if err := c.Run(context.Background(), booking.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	started, err := c.Store.GetTask(wanderlog.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status == store.TaskScheduled {
		t.Fatalf("task = %s — the booking closed and nothing started it", started.Status)
	}
	payload := startedAfter(t, c, wanderlog.ID)
	if payload["after"] != booking.ID || payload["awaitedStatus"] != string(store.TaskClosed) {
		t.Errorf("task.started = %+v", payload)
	}
}

func TestATickStartsATaskWhoseAwaitedTaskIsAlreadyOver(t *testing.T) {
	c := loop(t)
	booking, err := c.Store.CreateTask("book the four Japan stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	wanderlog := waitingOnTask(t, c, booking.ID, "add all of it to Wanderlog")

	if err := c.Store.SetTaskStatus(booking.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}

	c.Tick(context.Background(), time.Now())
	c.Wait()

	started, err := c.Store.GetTask(wanderlog.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status == store.TaskScheduled {
		t.Fatalf("task = %s — the sweep left it waiting on a task that is over",
			started.Status)
	}
	payload := startedAfter(t, c, wanderlog.ID)
	if payload["after"] != booking.ID || payload["awaitedStatus"] != string(store.TaskClosed) {
		t.Errorf("task.started = %+v", payload)
	}
}

func TestCancellingTheAwaitedTaskStartsTheOneWaitingOnIt(t *testing.T) {
	c := loop(t)
	booking, err := c.Store.CreateTask("book the four Japan stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	wanderlog := waitingOnTask(t, c, booking.ID, "add all of it to Wanderlog")

	if _, err := c.CancelSaid(booking.ID, ViaChannel); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	started, err := c.Store.GetTask(wanderlog.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status == store.TaskScheduled {
		t.Fatalf("task = %s — the cancel left it waiting for ever", started.Status)
	}
	payload := startedAfter(t, c, wanderlog.ID)
	if payload["after"] != booking.ID ||
		payload["awaitedStatus"] != string(store.TaskCancelled) {
		t.Errorf("task.started = %+v", payload)
	}
}
