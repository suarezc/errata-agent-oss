package tools

import (
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestReadingAStepListsItsLatestScreenshots(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	task, err := db.CreateTask("Book the room.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
		Title: "Book it", Brief: "book it"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for n := 1; n <= 4; n++ {
		shot, err := db.AddArtifact(store.ArtifactInput{TaskID: task.ID, StepID: step.ID,
			Kind: store.KindEvidence, Title: fmt.Sprintf("Screenshot %d", n),
			Body: fmt.Sprintf("The whole browser page, screenshot %d.\nTaken after: click %d", n, n),
			Meta: map[string]any{"contentType": "image/png", "shot": n}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, shot.ID)
	}

	out := ReadRecord(db, step.ID, nil)
	if !strings.Contains(out, "screenshot "+ids[3]+", taken after click 4") {
		t.Errorf("the newest screenshot is not listed:\n%s", out)
	}
	if strings.Contains(out, ids[0]) {
		t.Errorf("more than %d screenshots are listed:\n%s", StepShotsShown, out)
	}
	if strings.Index(out, ids[3]) > strings.Index(out, ids[1]) {
		t.Errorf("the screenshots are not newest first:\n%s", out)
	}

	labelled, err := db.AddArtifact(store.ArtifactInput{TaskID: task.ID, StepID: step.ID,
		Kind: store.KindEvidence, Title: "Screenshot 5",
		Body: "The whole page, top to bottom, taken automatically.\nTaken after: click 5",
		Meta: map[string]any{"contentType": "image/png", "shot": 5, "view": "page",
			"taken": "automatic"}})
	if err != nil {
		t.Fatal(err)
	}
	out = ReadRecord(db, step.ID, nil)
	if !strings.Contains(out, "screenshot "+labelled.ID+
		": the whole page, top to bottom, taken automatically after click 5") {
		t.Errorf("a screenshot is listed without what it shows and how it was taken:\n%s", out)
	}
}
