package core

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func TestCancellingTwiceIsCancellingOnce(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read", Brief: "read",
	}); err != nil {
		t.Fatal(err)
	}

	var wait sync.WaitGroup
	for range 3 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := c.Cancel(task.ID); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	c.Wait()

	events, err := c.Store.EventsForTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, event := range events {
		if event.Type == EventTaskCancelled {
			cancelled++
		}
	}
	if cancelled != 1 {
		t.Errorf("task.cancelled fired %d times", cancelled)
	}
	after, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.TaskCancelled {
		t.Errorf("task = %s", after.Status)
	}

	before := len(events)
	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if again, _ := c.Store.EventsForTask(task.ID); len(again) != before {
		t.Errorf("a second cancel wrote %d more events", len(again)-before)
	}
}

func TestCancellingEndsTheRunningStepsContext(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Check out", Brief: "check out",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Runner.StopTask(task.ID)
	c.Runner.Hold(task.ID, step.ID, cancel)

	if stopped := c.Runner.StopTask("t-someone-else"); stopped != 0 {
		t.Errorf("it stopped %d steps of another task", stopped)
	}
	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	default:
		t.Error("the running step was left running")
	}
}

func mustStep(t *testing.T, c *Core, id string) store.Step {
	t.Helper()
	step, err := c.Store.GetStep(id)
	if err != nil {
		t.Fatal(err)
	}
	return step
}

type blockedTool struct {
	entered chan struct{}
	once    sync.Once
}

func (*blockedTool) Name() string { return "held" }

func (b *blockedTool) Search(ctx context.Context, _ string) (string, error) {
	b.once.Do(func() { close(b.entered) })
	<-ctx.Done()
	return "", ctx.Err()
}

func TestCancellingATaskWhoseStepIsInAToolCallComesBackAtOnce(t *testing.T) {
	const worker = "You are errata-agent"
	held := &blockedTool{entered: make(chan struct{})}
	c := loop(t,
		model.MockRule{When: worker, Times: 1,
			Call: model.Calls(schema.Web, `{"query":"the pallet count"}`)},
		model.MockRule{When: worker, Reply: "Read it."},
	)
	c.Runner.Web = held
	task, err := c.Store.CreateTask("count the pallets", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(task.ID)

	t.Cleanup(func() { c.Runner.StopTask(task.ID) })
	select {
	case <-held.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the step never reached its tool call")
	}

	type answer struct {
		task store.Task
		err  error
	}
	came := make(chan answer, 1)
	go func() {
		after, err := c.Cancel(task.ID)
		came <- answer{after, err}
	}()
	var got answer
	select {
	case got = <-came:
	case <-time.After(20 * time.Second):
		t.Fatal("the cancel never came back: it is waiting on the lock the step it is " +
			"cancelling holds")
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.task.Status != store.TaskCancelled {
		t.Errorf("the cancel answered with a %s task", got.task.Status)
	}
	c.Wait()

	running, err := c.Store.ListSteps(task.ID)
	if err != nil || len(running) != 1 {
		t.Fatalf("steps = %+v, %v", running, err)
	}
	landed := mustStep(t, c, running[0].ID)
	if landed.Status != store.StepFailed {
		t.Errorf("the step is %s", landed.Status)
	}
	if class, _ := landed.Meta["failureClass"].(string); class != runner.ClassCancelled {
		t.Errorf("the step failed as %q", class)
	}

	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Errorf("the task has %d steps, and one was cancelled", len(steps))
	}
	events, err := c.Store.EventsForTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, event := range events {
		if event.Type == EventTaskCancelled {
			cancelled++
		}
	}
	if cancelled != 1 {
		t.Errorf("task.cancelled fired %d times", cancelled)
	}

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if again, _ := c.Store.EventsForTask(task.ID); len(again) != len(events) {
		t.Errorf("a second cancel wrote %d more events", len(again)-len(events))
	}
}

type moments []notify.Moment

func (m *moments) Say(moment notify.Moment) { *m = append(*m, moment) }

func (m moments) of(kind string) []notify.Moment {
	out := []notify.Moment{}
	for _, moment := range m {
		if moment.Kind == kind {
			out = append(out, moment)
		}
	}
	return out
}

func TestACancelledTaskStillSaysWhatItsStepsWrote(t *testing.T) {
	c := loop(t)
	said := &moments{}
	c.Reach(said)
	task, err := c.CreateTask("book the last night in Tokyo", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Runner.Push.Say(notify.Message(task.ID, "Booked the last night, confirmed."))
	if len(said.of(notify.KindMessage)) != 1 {
		t.Fatalf("moments = %+v — the step's words were not said on an open task", *said)
	}

	if err := c.Store.SetTaskStatus(task.ID, store.TaskCancelling); err != nil {
		t.Fatal(err)
	}
	c.Runner.Push.Say(notify.Message(task.ID,
		"the step was cancelled while a model call was in flight"))
	c.Push.Say(notify.Message(task.ID, "Which card should I use?"))
	if messages := said.of(notify.KindMessage); len(messages) != 3 {
		t.Errorf("a step's words on a cancelling task were swallowed: %+v", *said)
	}

	if err := c.Store.SetTaskStatus(task.ID, store.TaskCancelled); err != nil {
		t.Fatal(err)
	}
	c.Push.Say(notify.Cancelled(task.ID, "book the last night in Tokyo"))
	if len(said.of(notify.KindCancelled)) != 1 {
		t.Errorf("the cancellation itself was swallowed: %+v", *said)
	}
}

func TestTheCancellationQuotesTheGoalAsItWasAskedFor(t *testing.T) {
	c := loop(t)
	said := &moments{}
	c.Reach(said)

	task, err := c.Store.CreateTask("book the last night in Tokyo\n\nAmended "+
		c.ownerTime()+": make it the Sakura in Ikebukuro", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(task.Goal, "Amended ") {
		t.Fatalf("the goal was not amended: %q", task.Goal)
	}

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	cancelled := said.of(notify.KindCancelled)
	if len(cancelled) != 1 {
		t.Fatalf("cancellations = %+v", cancelled)
	}
	if cancelled[0].Goal != "book the last night in Tokyo" {
		t.Errorf("the owner was told %q was cancelled", cancelled[0].Goal)
	}
}

func TestCancellingLeavesWhatTheSpanWroteOpen(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book", Brief: "book",
	}); err != nil {
		t.Fatal(err)
	}
	owed, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The four stays are booked", Carrier: "the loop", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The first night is held", Carrier: "the loop", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.CloseEntry(settled.ID, store.EntryCompleted, "held it"); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	standing, err := c.Store.GetEntry(owed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if standing.Status != store.EntryPending || standing.ClosedHow != "" {
		t.Errorf("the cancelled span's entry = %+v", standing)
	}
	open, err := c.Store.OpenEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].ID != owed.ID {
		t.Errorf("the open list = %+v", open)
	}

	kept, err := c.Store.GetEntry(settled.ID)
	if err != nil || kept.Status != store.EntryCompleted || kept.ClosedHow != "held it" {
		t.Errorf("the settled entry = %+v (%v)", kept, err)
	}

	settles, err := c.Store.EventsOfType(EventLedgerSettled, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(settles) != 0 {
		t.Errorf("the cancel wrote %d ledger.settled event(s): %s", len(settles), settles[0].Payload)
	}
	events, err := c.Store.TaskEventsOfType(task.ID, EventTaskCancelled)
	if err != nil || len(events) != 1 {
		t.Fatalf("task.cancelled = %d (%v)", len(events), err)
	}
	var payload map[string]any
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if _, named := payload["withdrew"]; named {
		t.Errorf("task.cancelled names a withdrawal: %s", events[0].Payload)
	}
}

func TestCancellingTakesTheSpansWakesOffTheClock(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book", Brief: "book",
	}); err != nil {
		t.Fatal(err)
	}
	at := c.now().Add(time.Hour)
	its, err := c.Store.AddWake(store.WakeInput{
		Kind: store.WakeExact, At: at, Prompt: "Check the four stays went through.",
		TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	pills, err := c.Store.AddWake(store.WakeInput{
		Kind: store.WakeClock, At: at, Every: "24h", Prompt: "Remind him to take his pills.",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	off, err := c.Store.GetWake(its.ID)
	if err != nil || off.Standing() {
		t.Errorf("the cancelled span's wake = %+v (%v)", off, err)
	}
	on, err := c.Store.GetWake(pills.ID)
	if err != nil || !on.Standing() {
		t.Errorf("a standing wake of no span = %+v (%v)", on, err)
	}
	ended, err := c.Store.EventsOfType(EventWakeEnded, 10)
	if err != nil || len(ended) != 1 {
		t.Fatalf("wake.ended = %d (%v)", len(ended), err)
	}
	if !strings.Contains(string(ended[0].Payload), its.ID) {
		t.Errorf("wake.ended does not name %s: %s", its.ID, ended[0].Payload)
	}
}
