package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestKnownCarriesTheStandingIndexAndPreferencesCarryEachFileWhole(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	trip, err := db.CreateStandingDocument(store.StandingInput{
		Title: "New York, October", Brief: "NYC, Oct 10–14",
		Notes: "Dinner at Lucia is booked (p3).",
	})
	if err != nil {
		t.Fatal(err)
	}
	shop, err := db.CreateStandingDocument(store.StandingInput{
		Title: "Shirt store", Brief: "print-on-demand shirts",
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := store.StatusCompleted
	if _, _, err := db.UpdateStandingDocument(shop.ID,
		store.StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := db.WritePreferenceFile(store.PreferenceFile{
		ID: "everyday", Text: "Written down in a test.\n\n**No seafood.** The owner does not " +
			"eat seafood.\n\nThe hotel is on 29th and Park.",
	}); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.CreateStandingDocument(store.StandingInput{
		Title: store.PreferencesTitle, Kind: store.KindPreferences,
		Notes: "- m3 (observation): a line nobody kept",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.UpdateStandingDocument(legacy.ID,
		store.StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}

	task, err := db.CreateTask("book a museum day", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	known := Known(db, task)
	if len(known.Standing) != 2 || known.Standing[0].ID != trip.ID ||
		known.Standing[1].ID != shop.ID || !known.Standing[1].Completed() {
		t.Fatalf("standing = %+v, want the active one, then the completed one", known.Standing)
	}
	if known.Standing[0].Notes != "Dinner at Lucia is booked (p3)." ||
		known.Standing[0].Version != 1 {
		t.Errorf("the document came without its notes: %+v", known.Standing[0])
	}
	files := Preferences(db)
	if len(files) != 1 || files[0].ID != "everyday" ||
		!strings.HasSuffix(files[0].Text, "The hotel is on 29th and Park.") {
		t.Errorf("a task is told %+v, want the file with its prose whole", files)
	}
	for _, file := range files {
		if strings.Contains(file.Text, "a line nobody kept") {
			t.Error("a line of the retired document reached a prompt")
		}
	}
}

func TestAStepReadsTheStandingDocumentItWasGiven(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	task := func(goal string) store.Task {
		t.Helper()
		task, err := db.CreateTask(goal, store.Constraints{})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first, second := task("find restaurants"), task("do the museums")
	elsewhere := task("pick a printer")

	wrote := func(taskID string, kind store.ArtifactKind, title string) store.Artifact {
		t.Helper()
		a, err := db.AddArtifact(store.ArtifactInput{
			TaskID: taskID, StepID: "s1", Kind: kind, Title: title, Body: title,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	guide := wrote(first.ID, store.KindDraft, "Restaurant shortlist")

	noted := wrote(first.ID, store.KindEvidence, "Lucia's opening hours")

	trip, err := db.CreateStandingDocument(store.StandingInput{
		Title: "New York, October", Brief: "NYC, Oct 10–14",
		Notes: "Lucia is booked (seen " + guide.ID + ", " + noted.ID + ").",
	})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: second.ID, Kind: store.KindWorker, Title: "Write the day up",
		Brief: "one page", Inputs: []string{trip.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	r := &Runner{Store: db}
	given := r.standingFor(step)
	if len(given) != 1 || given[0].ID != trip.ID {
		t.Fatalf("the step was given %+v, want the document its plan named", given)
	}

	other, err := db.AddStep(store.StepInput{
		TaskID: elsewhere.ID, Kind: store.KindWorker, Title: "Write it up", Brief: "b",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.standingFor(other)) != 0 {
		t.Error("a step that named no document was given one anyway")
	}
}
