package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func aRunOn(t *testing.T, c *Core, goal string) *oneRun {
	t.Helper()
	span, err := c.Store.CreateTask(goal, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.spanStep(span)
	if err != nil {
		t.Fatal(err)
	}
	caller := &runner.Caller{Store: c.Store, Models: c.Models,
		LogPath: turnlog.ChannelPath(c.loopChannel())}
	r := &oneRun{core: c, channel: c.loopChannel(), win: c.win(c.loopChannel()),
		caller: caller, span: span, step: step}
	r.hands = c.Runner.OpenHands(span, step, caller,
		c.Runner.ToolSet(span.ID, step.ID), c.Runner.SecretsFor(step.ID), "", schema.Agent)
	return r
}

func TestAHandFaultLandsTheStepAndClosesNothing(t *testing.T) {
	c := loop(t)
	r := aRunOn(t, c, "fill the order in")
	r.said = "I got as far as the basket."
	r.fault = &runner.ToolFault{Class: runner.ClassTool, Rule: "tool_failed",
		Summary: "a tool failed: the driver would not answer"}

	r.land()
	c.Wait()

	step, err := c.Store.GetStep(r.step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step.Status != store.StepFailed {
		t.Errorf("step = %s, want the fault landed on it", step.Status)
	}
	if class, _ := step.Meta["failureClass"].(string); class != runner.ClassTool {
		t.Errorf("failureClass = %q — the record does not say what broke", class)
	}
	after, err := c.Store.GetTask(r.span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.TaskOpen {
		t.Errorf("task = %s — a broken hand closed the work", after.Status)
	}
	if events := taskEvents(t, c, r.span.ID, EventTaskClosed); len(events) != 0 {
		t.Errorf("task.closed events = %d, want none", len(events))
	}
}

func TestARunThatEndedWritesNoEnding(t *testing.T) {
	c := loop(t)
	r := aRunOn(t, c, "read the report")
	r.say("It is four pages and the numbers hold.")

	r.land()
	c.Wait()

	if status := spanStatus(t, c, r.span.ID); status != store.TaskClosed {
		t.Fatalf("span = %s, want it read as over", status)
	}
	if events := taskEvents(t, c, r.span.ID, EventTaskClosed); len(events) != 0 {
		t.Errorf("task.closed events = %d — something wrote an ending", len(events))
	}
	row, err := c.Store.GetTask(r.span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != store.TaskOpen || row.ClosedAt != nil {
		t.Errorf("the row says %s / %v — something wrote a lifecycle down",
			row.Status, row.ClosedAt)
	}
}

func TestAnOpenLedgerEntryOutlivesTheSpanItWasWrittenIn(t *testing.T) {
	c := loop(t)
	r := aRunOn(t, c, "chase the refund")
	r.say("I have asked them and I am waiting.")
	r.land()
	c.Wait()

	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title:   "the refund is back on the card",
		Carrier: "the loop, on " + r.span.ID,
		Anchor:  "m41",
	})
	if err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, r.span.ID); status != store.TaskClosed {
		t.Errorf("span = %s — something owed held a finished work order open", status)
	}
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	owed := false
	for _, open := range state.Ledger {
		owed = owed || open.ID == entry.ID
	}
	if !owed {
		t.Errorf("the entry is off the open list while it is still owed")
	}
}

func TestAnAnswerThatNeverReachedTheOwnerHoldsTheSpanOpen(t *testing.T) {
	c := loop(t)
	r := aRunOn(t, c, "read the report")
	r.say("It is four pages.")
	r.land()
	c.Wait()

	artifacts, err := c.Store.ListArtifacts(r.span.ID)
	if err != nil {
		t.Fatal(err)
	}
	said := ""
	for _, artifact := range artifacts {
		if artifact.Kind == store.KindAnswer {
			said = artifact.ID
		}
	}
	if said == "" {
		t.Fatal("the run wrote no answer")
	}
	if err := c.Store.SetArtifactMeta(said,
		map[string]any{store.MetaUndelivered: true}); err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, r.span.ID); status != store.TaskOpen {
		t.Errorf("span = %s — it read over with the owner still owed its words", status)
	}
}

func TestTheOwnersCancelStillEndsWhatStandsInFrontOfThem(t *testing.T) {
	c := loop(t)

	task, err := c.Store.CreateTask("order the part", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Order it", Brief: "order it",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if status := spanStatus(t, c, task.ID); status != store.TaskCancelled {
		t.Fatalf("span = %s after the owner called it off", status)
	}
}

func TestAnUnreadableRecordIsAnErrorAndNotAFact(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("order the part", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	c.Store.Close()

	if _, err := c.taskStillOpen(task.ID); err == nil {
		t.Error("an unreadable record read as a task that is not open")
	}
	if _, err := c.ListTasks(); err == nil {
		t.Error("an unreadable record read as nobody waiting")
	}
}

func TestARetiredParkWakesTheSpanWithTheFact(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "the page never answered")

	c.Tick(context.Background(), time.Now().Add(DefaultParkExpiry+time.Minute))
	c.Wait()

	window := loopWindow(t, c)
	if !strings.Contains(window, step.ID) || !strings.Contains(window, "retired") {
		t.Errorf("the retirement never reached the conversation:\n%s", window)
	}
	if events := taskEvents(t, c, span.ID, EventStepRetired); len(events) != 1 {
		t.Errorf("step.retired events = %d, want one", len(events))
	}
}

func TestAWorkerThatWroteNothingIsAFactOnTheConversation(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "stopped halfway")

	c.workerSaid(span.ID, step.ID, "", false)
	c.Wait()

	window := loopWindow(t, c)
	if !strings.Contains(window, step.ID) || !strings.Contains(window, "without writing anything") {
		t.Errorf("the empty run never reached the conversation:\n%s", window)
	}
}

func TestAWorkerAskingNothingIsStillAFact(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "stopped halfway")

	c.Asked(span.ID, step.ID, "")
	c.Wait()

	if window := loopWindow(t, c); !strings.Contains(window, "wrote none of it") {
		t.Errorf("a worker asking nothing vanished:\n%s", window)
	}
}

func TestAWakeForAClosedSpanStillReadsWhatArrived(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "stopped halfway")
	if err := c.Store.SetTaskStatus(span.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}

	c.workerSaid(span.ID, step.ID, "The order page finally answered: it is $12.40.", false)
	c.Wait()

	if window := loopWindow(t, c); !strings.Contains(window, "$12.40") {
		t.Fatalf("the worker's words never reached the conversation:\n%s", window)
	}
	if events := taskEvents(t, c, span.ID, EventLoopSaid); len(events) == 0 {
		t.Error("the wake read nothing: no turn ran on the words that arrived")
	}

	root, found, err := c.rootStep(span.ID)
	if err != nil || !found {
		t.Fatalf("rootStep = %v, %v", found, err)
	}
	if root.Status == store.StepFailed {
		t.Errorf("the run under a closed span landed failed: %q", root.ResultDetail)
	}
}

func TestFeedbackOnARunningTaskWakesIt(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the museums", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Feedback(context.Background(), task.ID,
		"the Whitney tickets are for the wrong day", ViaChannel); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if events := taskEvents(t, c, task.ID, EventLoopSaid); len(events) == 0 {
		t.Error("their words sat on a task nobody was working")
	}
}

func loopWindow(t *testing.T, c *Core) string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, turn := range turns {
		if turn.Kind == turnlog.KindItem {
			b.WriteString(turn.ToolOutput)
			b.WriteString("\n")
		}
	}
	return b.String()
}
