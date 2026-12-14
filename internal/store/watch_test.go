package store

import (
	"testing"
	"time"
)

func TestAWatchKeepsItsPartsAndCountsFalsesInARow(t *testing.T) {
	s := openTestStore(t)
	at := time.Date(2026, 10, 1, 13, 0, 0, 0, time.UTC)
	plain, err := s.AddWake(WakeInput{Kind: WakeCadence, At: at, Every: "2h",
		Prompt: "Stretch."})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Watching() || plain.Verdict != "" || plain.Falses != 0 {
		t.Fatalf("a plain wake reads as %+v", plain)
	}
	watch, err := s.AddWake(WakeInput{Kind: WakeCadence, At: at, Every: "2h",
		Prompt: "Tell him the fare.", Trigger: "the fare is under $180",
		Watch: "the Dec 2 fare on the airline's page", Deliverable: "the fare and the link",
		Stop: "Dec 2 has gone by"})
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.GetWake(watch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !read.Watching() || read.Watch != "the Dec 2 fare on the airline's page" ||
		read.Deliverable != "the fare and the link" || read.Stop != "Dec 2 has gone by" {
		t.Fatalf("the watch reads back as %+v", read)
	}

	for i, verdict := range []string{VerdictFalse, VerdictFalse, VerdictUnreadable,
		VerdictFalse} {
		when := at.Add(time.Duration(i) * time.Hour)
		judged, err := s.JudgeWake(watch.ID, verdict, when)
		if err != nil {
			t.Fatal(err)
		}
		want := []int{1, 2, 0, 1}[i]
		if judged.Verdict != verdict || judged.Falses != want || judged.JudgedAt != Stamp(when) {
			t.Fatalf("after %s: %+v, want %d falses", verdict, judged, want)
		}
	}

	if err := s.HoldWake(watch.ID, `{"why":"under"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndWake(watch.ID); err != nil {
		t.Fatal(err)
	}
	held, err := s.HeldWakes()
	if err != nil || len(held) != 1 || held[0].ID != watch.ID {
		t.Fatalf("held: %+v (%v)", held, err)
	}
	if took, err := s.TakeHeld(watch.ID, `{"why":"under"}`); err != nil || !took {
		t.Fatalf("the held delivery was not taken: %v (%v)", took, err)
	}
	if again, _ := s.TakeHeld(watch.ID, `{"why":"under"}`); again {
		t.Error("a held delivery was taken twice")
	}
}

func TestWatchArtifactsAreWhatThatWatchsWatchersWrote(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("watch the fare", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	wrote := func(watch, title string) {
		step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: title,
			Meta: map[string]any{StepMetaWatch: watch}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID,
			Kind: KindDigest, Title: title, Body: title}); err != nil {
			t.Fatal(err)
		}
	}
	wrote("wake-a", "first")
	wrote("wake-b", "other")
	wrote("wake-a", "second")
	got, err := s.WatchArtifacts("wake-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "second" || got[1].Title != "first" {
		t.Fatalf("wake-a's artifacts are %+v", got)
	}
}
