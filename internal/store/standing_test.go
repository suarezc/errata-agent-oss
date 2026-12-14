package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAStoreWithTheTreeOffKeepsTheType(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "beside"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "copy.db")
	s, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.treeOn() {
		t.Fatal("the copy owns a memory tree")
	}
	d, err := s.CreateStandingDocument(StandingInput{Title: "Oregon", Kind: KindProject, Type: "trip"})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	row, err := reopened.GetStandingDocument(d.ID)
	if err != nil || row.Type != "trip" {
		t.Errorf("the type after a reopen is %q (%v)", row.Type, err)
	}
}

func TestANewTypeColumnIsFilledFromTheFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.CreateStandingDocument(StandingInput{Title: "Oregon", Kind: KindProject, Type: "trip"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec("ALTER TABLE standing_documents DROP COLUMN type"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	row, err := reopened.GetStandingDocument(d.ID)
	if err != nil || row.Type != "trip" {
		t.Errorf("the type after the column was added is %q (%v)", row.Type, err)
	}
	if edited := eventsOf(t, reopened, EventStandingHandEdited); len(edited) != 0 {
		t.Errorf("filling the column read as a hand edit: %v", edited)
	}
}

func TestAStandingDocumentRoundTrips(t *testing.T) {
	s := openTestStore(t)
	d, err := s.CreateStandingDocument(StandingInput{
		Title: "New York, October",
		Brief: "NYC, Oct 10–14, two of us, mid budget, no seafood",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.ID, "doc-") {
		t.Errorf("standing id = %q, want one a reader can see is a document", d.ID)
	}
	if d.Status != StatusActive || d.Kind != KindWorkstream || d.Version != 0 || d.Notes != "" {
		t.Errorf("a new document = %+v, want one nothing has been written into yet", d)
	}

	first := "Nothing booked yet."
	if _, _, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Notes: &first}); err != nil {
		t.Fatal(err)
	}
	second := "Dinner at Lucia is booked for the 11th (a4)."
	written, changed, err := s.UpdateStandingDocument(d.ID, StandingUpdate{
		Notes: &second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if written.Version != 2 {
		t.Errorf("version = %d, want 2", written.Version)
	}
	if written.Notes != second {
		t.Errorf("notes = %q — they were appended to rather than rewritten", written.Notes)
	}
	if cited := CitedArtifacts(written.Notes); len(cited) != 1 || cited[0] != "a4" {
		t.Errorf("the notes cite %v, want a4", cited)
	}
	if strings.Join(changed, "|") != "notes" {
		t.Errorf("changed = %v, want the notes", changed)
	}

	brief := "NYC, Oct 10–14, three of us now, mid budget, no seafood"
	updated, changed, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Brief: &brief})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0] != "brief" || updated.Brief != brief {
		t.Errorf("update = %+v, changed %v", updated, changed)
	}
	if updated.Version != 2 {
		t.Errorf("version = %d — editing the brief is not a new version of the notes",
			updated.Version)
	}
	if _, again, err := s.UpdateStandingDocument(d.ID,
		StandingUpdate{Brief: &brief}); err != nil || len(again) != 0 {
		t.Errorf("writing the same brief reported %v, %v — nothing moved", again, err)
	}

	completed := StatusCompleted
	done, changed, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Status: &completed})
	if err != nil {
		t.Fatal(err)
	}
	if !done.Completed() || done.Notes != second || strings.Join(changed, "|") != "status" {
		t.Errorf("completed = %+v, changed %v — completing is not deleting", done, changed)
	}
	window, err := s.StandingWindow(StandingWindowSize)
	if err != nil || len(window) != 1 || !window[0].Completed() {
		t.Errorf("window = %+v, %v — a completed document pads the window", window, err)
	}
	if _, err := s.GetStandingDocument("d9"); err == nil {
		t.Error("a standing document that is not there was found anyway")
	}
}

func TestATaskThatReadsAStandingDocumentIsListedBothWays(t *testing.T) {
	s := openTestStore(t)
	trip, err := s.CreateStandingDocument(StandingInput{
		Title: "New York, October", Notes: "Lucia is the pick.",
	})
	if err != nil {
		t.Fatal(err)
	}
	later, err := s.CreateTask("do the museums", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddStep(StepInput{
		TaskID: later.ID, Kind: KindWorker, Title: "Read what we know",
		Brief: "read it", Inputs: []string{trip.ID},
	}); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.TasksReadingStanding(trip.ID)
	if err != nil || len(tasks) != 1 || tasks[0].ID != later.ID {
		t.Fatalf("tasks reading %s = %+v, %v", trip.ID, tasks, err)
	}
	if read, err := s.StandingReadByTask(later.ID); err != nil || len(read) != 1 ||
		read[0].ID != trip.ID {
		t.Fatalf("standing read by %s = %+v, %v", later.ID, read, err)
	}
}
