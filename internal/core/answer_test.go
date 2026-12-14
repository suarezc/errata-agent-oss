package core

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func answerStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func systemReport(t *testing.T, db *store.Store, task store.Task, note string) {
	t.Helper()
	if _, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindReport, Title: "Report — " + task.Goal,
		Body: "# " + task.Goal + "\n\n" + note + "\n\nAccepted spend: $0.00.\n\n## Steps\n",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheAnswerIsTheWordsTheRunWrote(t *testing.T) {
	db := answerStore(t)
	task, err := db.CreateTask("find a table for four", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Write it up", Brief: "write it up",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(step.ID, store.StepDone, "Wrote up three tables.", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindDraft, Title: "Working notes",
		Body: "Lucia looked best; check Mina.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer — " + task.Goal,
		Body: "Lucia at 7:30, Mina at 8, Rosalia's at 8:15.",
	}); err != nil {
		t.Fatal(err)
	}
	systemReport(t, db, task, "The task closed because it ran out of steps.")

	answer, err := Answer(db, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if answer != "Lucia at 7:30, Mina at 8, Rosalia's at 8:15." {
		t.Errorf("answer = %q, want the words the run wrote", answer)
	}
	if strings.Contains(answer, "Working notes") ||
		strings.Contains(answer, "check Mina") {
		t.Errorf("answer = %q — a document nobody delivered is in it", answer)
	}
}

func TestATaskThatWroteNothingSaysTheNoteItClosedOn(t *testing.T) {
	db := answerStore(t)
	task, err := db.CreateTask("when do I have the comedy attic on my nyc trip?",
		store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, done := range []struct{ title, summary string }{
		{"Open the trip plan", "Opened the Wanderlog trip for New York."},
		{"Find the Comedy Attic", "The Comedy Attic is Friday 21 November, 9:30pm."},
	} {
		step, err := db.AddStep(store.StepInput{
			TaskID: task.ID, Kind: store.KindWorker, Title: done.title, Brief: done.title,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.FinishStep(step.ID, store.StepDone, done.summary, ""); err != nil {
			t.Fatal(err)
		}
	}
	systemReport(t, db, task, "The task closed because everything landed.")

	answer, err := Answer(db, task.ID)
	if err != nil {
		t.Fatal(err)
	}

	for _, part := range []string{"The task closed because everything landed.",
		"Accepted spend", "## Steps"} {
		if !strings.Contains(answer, part) {
			t.Errorf("answer = %q, want the whole report and %q is missing", answer, part)
		}
	}
}

func TestAFailedStepIsSaidFirst(t *testing.T) {
	db := answerStore(t)
	task, err := db.CreateTask("book the table", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	read, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the listing", Brief: "read it",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(read.ID, store.StepDone, "Lucia takes bookings at 7:30.", ""); err != nil {
		t.Fatal(err)
	}
	book, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book the table",
		Brief: "book it", Consequential: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(book.ID, store.StepFailed, "The booking page asked to sign in.",
		"blocked"); err != nil {
		t.Fatal(err)
	}
	systemReport(t, db, task, "The task closed because a step failed.")
	if err := db.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}

	answer, err := Answer(db, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(answer, "One step of this failed: Book the table.\n\n") {
		t.Fatalf("answer = %q, want the failure said first", answer)
	}
	if !strings.Contains(answer, "The task closed because a step failed.") {
		t.Errorf("answer = %q — the note it closed on is under the line", answer)
	}
}

func TestACancelledTaskSaysSo(t *testing.T) {
	db := answerStore(t)
	task, err := db.CreateTask("book the table", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	systemReport(t, db, task, "The task closed because the owner cancelled it.")
	if err := db.SetTaskStatus(task.ID, store.TaskCancelled); err != nil {
		t.Fatal(err)
	}

	answer, err := Answer(db, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(answer, "This was cancelled before it finished.") {
		t.Fatalf("answer = %q", answer)
	}
	if !strings.Contains(answer, "the owner cancelled it") {
		t.Errorf("answer = %q — the closing note stands in when there is nothing else", answer)
	}
}

func taskEvents(t *testing.T, c *Core, taskID, eventType string) []store.Event {
	t.Helper()
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	out := []store.Event{}
	for _, event := range events {
		if event.Type == eventType {
			out = append(out, event)
		}
	}
	return out
}

func quoted(text string) string {
	out, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func toolTurns(t *testing.T, c *Core, taskID string) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.TaskPath(taskID))
	if err != nil {
		t.Fatal(err)
	}
	out := []turnlog.Turn{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindTool {
			out = append(out, turn)
		}
	}
	return out
}
