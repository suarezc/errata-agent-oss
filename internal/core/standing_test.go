package core

import (
	"context"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func keeperTurns(t *testing.T, c *Core, taskID string) int {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.TaskPath(taskID))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, turn := range turns {
		if turn.Seat == turnlog.SeatWriter {
			n++
		}
	}
	return n
}

// maintainingLoop has a writer pass ready that would write the day.
func maintainingLoop(t *testing.T) *Core {
	t.Helper()
	return loop(t, model.DeskWrites(map[string]string{"$DOC": "A day."}))
}

func theTrip(t *testing.T, c *Core) store.StandingDocument {
	t.Helper()
	document, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "New York trip", Brief: "NYC in October", Notes: "Nothing booked yet.",
	})
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func aTaskAbout(t *testing.T, c *Core, documentID, goal string) store.Task {
	t.Helper()
	task, err := c.Store.CreateTask(goal, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book them", Brief: "book them",
		Inputs: []string{documentID},
	}); err != nil {
		t.Fatal(err)
	}
	return task
}

func versions(t *testing.T, c *Core, documentID string) []StandingVersion {
	t.Helper()
	history, err := c.StandingHistory(documentID)
	if err != nil {
		t.Fatal(err)
	}
	return history
}

func TestCancellingATaskThatDidNothingLeavesTheNotesAlone(t *testing.T) {
	c := maintainingLoop(t)
	document := theTrip(t, c)
	task := aTaskAbout(t, c, document.ID, "book the museums")

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if history := versions(t, c, document.ID); len(history) != 0 {
		t.Fatalf("a task that did nothing rewrote the notes anyway: %+v", history)
	}
	if turns := keeperTurns(t, c, task.ID); turns != 0 {
		t.Errorf("keeper turns = %d, want none", turns)
	}
	after, err := c.Store.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != 1 || after.Notes != "Nothing booked yet." {
		t.Errorf("notes v%d = %q", after.Version, after.Notes)
	}
}

func TestCancellingATaskThatGotSomewhereStillTeachesNothing(t *testing.T) {
	c := maintainingLoop(t)
	document := theTrip(t, c)
	task, err := c.Store.CreateTask("book the museums", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	asked, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book them", Brief: "book them",
		Inputs: []string{document.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(asked.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(asked.ID, store.StepProposal,
		"The Whitney wants a member number.", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Write it up",
		Brief: "write it up", Depends: []string{asked.ID},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if turns := keeperTurns(t, c, task.ID); turns != 0 {
		t.Errorf("keeper turns = %d — a cancelled task was read for lessons", turns)
	}
	if history := versions(t, c, document.ID); len(history) != 0 {
		t.Fatalf("a cancelled task rewrote the notes: %+v", history)
	}
	after, err := c.Store.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != 1 || after.Notes != "Nothing booked yet." {
		t.Errorf("notes v%d = %q", after.Version, after.Notes)
	}
}

func TestATaskThatEndedOnAFailedStepTeachesNothing(t *testing.T) {
	c := maintainingLoop(t)
	document := theTrip(t, c)
	task := aTaskAbout(t, c, document.ID, "book the museums")
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(steps[0].ID, store.StepFailed,
		"The checkout never came back.", ""); err != nil {
		t.Fatal(err)
	}

	_ = c.Store.Append(EventTaskStalledClosed,
		store.EventIDs{TaskID: task.ID, StepID: steps[0].ID},
		map[string]any{"stepId": steps[0].ID, "reason": "The checkout never came back."})

	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "The checkout never came back and nothing is booked.",
	}); err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, task.ID); status != store.TaskClosed {
		t.Fatalf("span = %s, want it read as over", status)
	}
	c.settleSpan(task)
	c.Wait()

	if len(taskEvents(t, c, task.ID, EventTaskStalledClosed)) != 1 {
		t.Fatal("nothing on the record says this task failed")
	}
	if turns := keeperTurns(t, c, task.ID); turns != 0 {
		t.Errorf("keeper turns = %d — a failed task was read for lessons", turns)
	}
	if len(taskEvents(t, c, task.ID, EventStandingUpdated)) != 0 {
		t.Error("a failed task rewrote the notes")
	}
	after, err := c.Store.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != 1 || after.Notes != "Nothing booked yet." {
		t.Errorf("notes v%d = %q", after.Version, after.Notes)
	}
}

func TestTheDayPassRewritesOneDocumentAndOpensAnother(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	document := theTrip(t, c)
	task := aTaskAbout(t, c, document.ID, "book the museums")
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	wrote, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: steps[0].ID, Kind: store.KindDraft,
		Title: "Museum day", Body: "The Whitney, 11am on the 12th.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(steps[0].ID, store.StepDone, "Booked the Whitney.", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Append(EventTaskClosed, store.EventIDs{TaskID: task.ID},
		map[string]any{}); err != nil {
		t.Fatal(err)
	}

	path, raw := documentFile(t, c, document.ID, func(d *store.StandingDocument) {
		d.Notes = "The Whitney is booked for the 12th (seen " + wrote.ID + ")."
	})
	c.Models.MockRules = append([]model.MockRule{model.DeskWrites(map[string]string{
		"$DOC": "The museums were booked.", path: raw,
		"workstreams/two-bed-in-cambridge.md": "# Two-bed in Cambridge\n\nThree viewings booked.",
	})}, c.Models.MockRules...)

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}

	after, err := c.Store.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != 2 ||
		after.Notes != "The Whitney is booked for the 12th (seen "+wrote.ID+")." {
		t.Fatalf("notes v%d = %q", after.Version, after.Notes)
	}
	if cited := store.CitedArtifacts(after.Notes); len(cited) != 1 || cited[0] != wrote.ID {
		t.Errorf("the notes cite %v, want what the task wrote", cited)
	}
	documents, err := c.Store.ListStandingDocuments()
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 {
		t.Fatalf("documents = %+v, want the trip and the new subject", documents)
	}
	opened := store.StandingDocument{}
	for _, d := range documents {
		if d.ID != document.ID {
			opened = d
		}
	}
	if opened.Title != "Two-bed in Cambridge" || opened.Notes != "Three viewings booked." {
		t.Fatalf("the new document = %+v", opened)
	}
	if opened.Brief != "" {
		t.Errorf("the keeper wrote the owner's brief: %q", opened.Brief)
	}

	if history := versions(t, c, opened.ID); len(history) != 1 || history[0].Version != 1 {
		t.Errorf("the new document's history = %+v", history)
	}
	events, err := c.Store.EventsForStanding(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != EventStandingCreated {
		t.Fatalf("events for the new document = %+v", events)
	}
}

// What the writer changed lands only on done.
func TestAPassThatEndsWithoutDoneLeavesTheDocumentAlone(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	document := theTrip(t, c)
	aTaskAbout(t, c, document.ID, "book the museums")
	path, raw := documentFile(t, c, document.ID, func(d *store.StandingDocument) {
		d.Notes = "Rewritten and never handed in."
	})
	edit := model.DeskWrites(map[string]string{"$DOC": "A day.", path: raw})
	edit.Also = nil
	c.Models.MockRules = append([]model.MockRule{edit,
		{When: "<call_output", Reply: "I stopped here."}}, c.Models.MockRules...)

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err == nil {
		t.Error("a pass that ended without done gave no error")
	}

	after, err := c.Store.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != 1 || after.Notes != "Nothing booked yet." {
		t.Errorf("notes v%d = %q, want the document as it was", after.Version, after.Notes)
	}
	if history := versions(t, c, document.ID); len(history) != 0 {
		t.Errorf("the pass left versions behind: %+v", history)
	}
	if documents, err := c.Store.ListStandingDocuments(); err != nil || len(documents) != 1 {
		t.Errorf("documents = %+v, %v", documents, err)
	}
}

func TestTheOwnersEditIsAVersionOfItsOwn(t *testing.T) {
	c := loop(t)
	document, err := c.CreateStanding("New York trip")
	if err != nil {
		t.Fatal(err)
	}
	notes := "Dinner at Lucia is booked for the 11th."
	updated, err := c.UpdateStanding(document.ID, store.StandingUpdate{Notes: &notes})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 1 || updated.Notes != notes {
		t.Fatalf("notes v%d = %q", updated.Version, updated.Notes)
	}
	history := versions(t, c, document.ID)
	if len(history) != 1 || history[0].By != ByOwner || history[0].TaskID != "" {
		t.Fatalf("history = %+v", history)
	}
	completed := store.StatusCompleted
	done, err := c.UpdateStanding(document.ID, store.StandingUpdate{Status: &completed})
	if err != nil {
		t.Fatal(err)
	}
	if !done.Completed() || done.Notes != notes {
		t.Errorf("completed = %+v — completing is not deleting", done)
	}
}
