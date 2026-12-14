package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const (
	theClaim     = "All five reminders are set in the Errata Agent calendar."
	theComplaint = "those five events are on your calendar, not mine — I can't see them"
)

func theWrongTask(t *testing.T, c *Core) store.Task {
	t.Helper()
	task := aTaskThatFound(t, c, "set five reminders before the rail passes go on sale", theClaim)

	steps, err := c.Store.ListSteps(task.ID)
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
	if _, err := c.Store.ClaimStep(steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(steps[0].ID, store.StepDone, theClaim, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer", Body: theClaim,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Japan in October", Brief: "rail passes, October",
		Notes: "Reminders: done — " + theClaim,
	}); err != nil {
		t.Fatal(err)
	}

	if err := c.Store.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}
	fresh, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func TestFeedbackOnACancelledTaskIsRecordedAndDoesNotReopenIt(t *testing.T) {
	c := onWriter(t)
	task := aTaskThatFound(t, c, "book the museums", "The Whitney wants a member number.")
	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}

	after, err := c.Feedback(context.Background(), task.ID,
		"you never told me the Whitney needed a number", ViaChannel)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()

	said, err := c.Store.FeedbackOn(task.ID)
	if err != nil || len(said) != 1 {
		t.Errorf("the feedback on the record = %v, %v", said, err)
	}
	if after.Status != store.TaskCancelled {
		t.Errorf("a cancelled task came back %s", after.Status)
	}
	if len(taskEvents(t, c, task.ID, EventTaskReopened)) != 0 {
		t.Error("a cancelled task was reopened")
	}

	if turns := writerTurns(t, c); turns != 0 {
		t.Errorf("writer turns = %d: the owner's word waits for the day pass", turns)
	}
}

func TestFeedbackOnARunningTaskChangesItsGoalAndNothingElse(t *testing.T) {
	c := onWriter(t)
	task := aTaskThatFound(t, c, "draft the memo", "A first draft.")

	after, err := c.Feedback(context.Background(), task.ID, "that draft is far too long", ViaChannel)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if after.Status != store.TaskOpen {
		t.Errorf("a running task came back %s", after.Status)
	}
	if !strings.Contains(after.Goal, "far too long") {
		t.Errorf("the goal does not carry what the owner said:\n%s", after.Goal)
	}
	if len(taskEvents(t, c, task.ID, EventTaskReopened)) != 0 {
		t.Error("a task that was already open was reopened")
	}
}

func theReopenPrompt(t *testing.T, c *Core, _ string) (string, bool) {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		if strings.Contains(turn.Prompt, "The owner says this task got it wrong") {
			return turn.Prompt, true
		}
	}
	return "", false
}

func writerSaw(t *testing.T, c *Core, want string) bool {
	t.Helper()

	for _, path := range recordLogs(t, c) {
		turns, err := turnlog.Read(c.Store.DataDir(), path)
		if err != nil {
			continue
		}
		for _, turn := range turns {
			if strings.Contains(turn.Prompt, want) {
				return true
			}
		}
	}
	return false
}

func TestTheOwnersWordReopensTheTaskWithNoWriterPass(t *testing.T) {
	c := loop(t,
		writesRecord("Accounts and what is shared"),
		model.MockRule{
			When: "The owner says this task got it wrong", Unless: "<call_output", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"Which way should the reminders `+
				`reach you — a message on this thread?","attach":null}]}`),
		},
		model.MockRule{
			When: "The owner says this task got it wrong", Times: 1,
			Reply: "Waiting on which way suits you.",
		},
	)
	task := theWrongTask(t, c)

	if _, err := c.Feedback(context.Background(), task.ID, theComplaint, ViaChannel); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if turns := writerTurns(t, c); turns != 0 {
		t.Errorf("writer turns = %d: the owner's word waits for the day pass", turns)
	}
	if writerSaw(t, c, theComplaint) {
		t.Error("a writer pass was shown what the owner said")
	}
	if len(taskEvents(t, c, task.ID, EventTaskFeedback)) != 1 {
		t.Error("no task.feedback event was written")
	}
	said, err := c.Store.FeedbackOn(task.ID)
	if err != nil || len(said) != 1 || !strings.Contains(said[0], "not mine") {
		t.Fatalf("the feedback on the record = %v, %v", said, err)
	}

	reopened := taskEvents(t, c, task.ID, EventTaskReopened)
	if len(reopened) != 1 {
		t.Fatalf("task.reopened events = %d, want the one", len(reopened))
	}
	prompt, found := theReopenPrompt(t, c, task.ID)
	if !found {
		t.Fatal("the reopened work was never put to the loop")
	}
	if !strings.Contains(prompt, theComplaint) {
		t.Errorf("the reopen brief does not carry the owner's words:\n%s", prompt)
	}

	if onePager := c.OnePager(); onePager != "" {
		t.Errorf("the one-pager was written outside the day pass: %q", onePager)
	}
}
