package core

import (
	"context"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = at
}

func timed(t *testing.T, at time.Time, rules ...model.MockRule) (*Core, *clock, *browser.Fake) {
	t.Helper()
	c := loop(t, rules...)
	hands := &clock{at: at}
	fake := browser.NewFake()
	c.Now = hands.now
	c.Runner.Now = hands.now
	c.Runner.Browser = fake
	return c, hands, fake
}

func TestATaskForALaterMomentIsScheduledAndNotPlanned(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base)
	moment := base.Add(time.Hour)

	task, err := c.CreateTaskAt("get two tickets when they go on sale",
		store.Constraints{}, nil, moment.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != store.TaskScheduled {
		t.Fatalf("status = %s, want scheduled", task.Status)
	}
	if task.NotBefore == nil || *task.NotBefore != moment.Format(time.RFC3339) {
		t.Errorf("notBefore = %v", task.NotBefore)
	}
	if steps, _ := c.Store.ListSteps(task.ID); len(steps) != 0 {
		t.Errorf("a scheduled task was planned: %+v", steps)
	}
	if !hasEvent(t, c, task.ID, EventTaskScheduled) {
		t.Error("the schedule is not on the record")
	}
	if hasEvent(t, c, task.ID, EventWorkBegun) {
		t.Error("a scheduled task opened its step at intake")
	}

	c.Tick(context.Background(), hands.now())
	if again, _ := c.Store.GetTask(task.ID); again.Status != store.TaskScheduled {
		t.Fatalf("status = %s — it started an hour early", again.Status)
	}

	hands.set(moment.Add(-4 * time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	started, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status == store.TaskScheduled {
		t.Fatalf("status = %s — the lead came and nothing happened", started.Status)
	}
	if !hasEvent(t, c, task.ID, EventTaskStarted) || !hasEvent(t, c, task.ID, EventWorkBegun) {
		t.Error("the task was opened without being started or begun")
	}
	if steps, _ := c.Store.ListSteps(task.ID); len(steps) == 0 {
		t.Error("the started task has no plan")
	}
}

func TestAMomentAlreadyHereStartsAtOnce(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base)

	near, err := c.CreateTaskAt("get two tickets", store.Constraints{}, nil,
		base.Add(2*time.Minute).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if near.Status != store.TaskOpen || near.NotBefore == nil {
		t.Errorf("a task for two minutes' time = %s, %v", near.Status, near.NotBefore)
	}
	past, err := c.CreateTaskAt("get two tickets", store.Constraints{}, nil,
		base.Add(-time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if past.Status != store.TaskOpen {
		t.Errorf("a task for an hour ago = %s", past.Status)
	}

	if _, err := c.CreateTaskAt("get two tickets", store.Constraints{}, nil,
		"next tuesday"); err == nil {
		t.Error("an unreadable moment was accepted")
	}
}

func TestAScheduledTaskCanBeCancelledBeforeItStarts(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base)
	task, err := c.CreateTaskAt("get two tickets", store.Constraints{}, nil,
		base.Add(time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	cancelled, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != store.TaskCancelled {
		t.Fatalf("status = %s", cancelled.Status)
	}

	hands.set(base.Add(time.Hour))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if again, _ := c.Store.GetTask(task.ID); again.Status != store.TaskCancelled {
		t.Errorf("status = %s — the clock started a cancelled task", again.Status)
	}
	if steps, _ := c.Store.ListSteps(task.ID); len(steps) != 0 {
		t.Errorf("a cancelled task was begun: %+v", steps)
	}
}

const ticketBrief = "two seats the moment they open"

func ticketScript() []model.MockRule {
	return []model.MockRule{
		{
			When: ticketBrief, Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url":"https://tickets.example/show","why":"the seats are behind a page"}`),
		},
		{
			When:  `name="browser_open"`,
			Reply: "The seats were taken at the moment.",
		},
	}
}

func hasEvent(t *testing.T, c *Core, taskID, want string) bool {
	t.Helper()
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == want {
			return true
		}
	}
	return false
}
