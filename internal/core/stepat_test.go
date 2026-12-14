package core

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func messageFinish(brief, body string) []model.MockRule {
	return telling(brief, body)
}

func stepAt(t *testing.T, c *Core, taskID, title, brief string, at time.Time) store.Step {
	t.Helper()
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: taskID, Kind: store.KindWorker, Title: title, Brief: brief})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(c.Store.DataDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE steps SET moment = ? WHERE id = ?",
		at.UTC().Format(time.RFC3339), step.ID); err != nil {
		t.Fatal(err)
	}
	read, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

const twoMomentAsk = "Send me a message in 2 minutes and one at 5:20, " +
	"both saying 'you got this'"

func TestTwoMomentsAreTwoStepsAndEachSaysItsPieceWhenItLands(t *testing.T) {
	base := time.Date(2026, 9, 8, 16, 53, 0, 0, time.UTC)
	first := time.Date(2026, 9, 8, 16, 55, 0, 0, time.UTC)
	second := time.Date(2026, 9, 8, 17, 20, 0, 0, time.UTC)
	rules := append(messageFinish("say it at 16:55", "you got this"),
		messageFinish("say it at 17:20", "you got this")...)
	c, hands, _ := timed(t, base, rules...)
	said := &moments{}
	c.Reach(said)

	task, err := c.Store.CreateTask(twoMomentAsk, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	stepAt(t, c, task.ID, "Say it at 16:55", "say it at 16:55", first)
	stepAt(t, c, task.ID, "Say it at 17:20", "say it at 17:20", second)

	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want the two moments the ask has", len(steps))
	}
	for i, want := range []time.Time{first, second} {
		if steps[i].Moment == nil || *steps[i].Moment != want.UTC().Format(time.RFC3339) {
			t.Fatalf("%s moment = %v, want %s", steps[i].ID, steps[i].Moment, want)
		}
		if steps[i].Status != store.StepPending {
			t.Errorf("%s is %s before its moment", steps[i].ID, steps[i].Status)
		}
	}

	c.Tick(context.Background(), hands.now())
	c.Wait()
	if len(*said) != 0 {
		t.Fatalf("what was said before either moment: %+v", *said)
	}

	hands.set(first)
	c.Tick(context.Background(), hands.now())
	c.Wait()

	messages := said.of(notify.KindMessage)
	if len(messages) != 1 || strings.TrimSpace(messages[0].Body) != "you got this" {
		t.Fatalf("at the first moment the owner got %+v", *said)
	}
	steps, _ = c.Store.ListSteps(task.ID)
	if steps[0].Status != store.StepDone {
		t.Errorf("s1 = %s at its moment", steps[0].Status)
	}
	if steps[1].Status != store.StepPending {
		t.Errorf("s2 = %s twenty-five minutes early", steps[1].Status)
	}
	if status := spanStatus(t, c, task.ID); status != store.TaskOpen {
		t.Fatalf("span = %s — it read over with a moment it still owed", status)
	}

	hands.set(second)
	c.Tick(context.Background(), hands.now())
	c.Wait()

	if messages := said.of(notify.KindMessage); len(messages) != 2 {
		t.Fatalf("messages = %d, want one per moment: %+v", len(messages), *said)
	}
	if status := spanStatus(t, c, task.ID); status != store.TaskClosed {
		t.Fatalf("span = %s after both moments", status)
	}

	if events := taskEvents(t, c, task.ID, EventTaskClosed); len(events) != 0 {
		t.Errorf("task.closed events = %d, want none", len(events))
	}
	if len(*said) != 2 {
		t.Errorf("what reached the owner = %+v", *said)
	}

	want := []string{
		EventStepDue, runner.EventStepClaimed,
		EventStepDue, runner.EventStepClaimed,
	}
	if got := loopEvents(t, c, task.ID, want...); strings.Join(got, ",") !=
		strings.Join(want, ",") {
		t.Errorf("the task ran as %v,\nwant %v", got, want)
	}
}

func loopEvents(t *testing.T, c *Core, taskID string, kinds ...string) []string {
	t.Helper()
	wanted := map[string]bool{}
	for _, kind := range kinds {
		wanted[kind] = true
	}
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, event := range events {
		if wanted[event.Type] {
			out = append(out, event.Type)
		}
	}
	return out
}

func TestAnAnswerForAMomentWaitsForItAndIsSaidOnce(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	moment := base.Add(time.Hour)

	c, hands, fake := timed(t, base,
		telling("You are errata-agent", "The doors open at one.")...)
	said := &moments{}
	c.Reach(said)

	task, err := c.CreateTaskAt("tell me when the doors open", store.Constraints{}, nil,
		moment.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != store.TaskScheduled {
		t.Fatalf("status = %s", task.Status)
	}

	hands.set(moment.Add(-4 * time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()

	if status := spanStatus(t, c, task.ID); status != store.TaskClosed {
		t.Fatalf("span = %s in the lead", status)
	}
	if len(*said) != 0 {
		t.Fatalf("the owner was told four minutes early: %+v", *said)
	}
	if !hasEvent(t, c, task.ID, EventChannelHeld) {
		t.Fatal("nothing was written down to be said at the moment")
	}

	restarted := New(c.Store, c.Models, fake)
	t.Cleanup(restarted.Wait)
	restarted.Now = hands.now
	restarted.Runner.Now = hands.now
	restartedSaid := &moments{}
	restarted.Reach(restartedSaid)

	hands.set(moment.Add(-time.Minute))
	restarted.Tick(context.Background(), hands.now())
	restarted.Wait()
	if len(*restartedSaid) != 0 {
		t.Fatalf("a restart said it early: %+v", *restartedSaid)
	}

	hands.set(moment)
	restarted.Tick(context.Background(), hands.now())
	restarted.Wait()

	out := restartedSaid.of(notify.KindMessage)
	if len(out) != 1 || !strings.Contains(out[0].Body, "doors open at one") {
		t.Fatalf("what reached the owner at the moment = %+v", *restartedSaid)
	}

	hands.set(moment.Add(time.Minute))
	restarted.Tick(context.Background(), hands.now())
	restarted.Wait()
	if len(*restartedSaid) != 1 {
		t.Errorf("it was said %d times: %+v", len(*restartedSaid), *restartedSaid)
	}
	if len(taskEvents(t, c, task.ID, EventChannelReleased)) != 1 {
		t.Errorf("releases = %d", len(taskEvents(t, c, task.ID, EventChannelReleased)))
	}
}
