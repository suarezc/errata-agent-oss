package store

import "testing"

func TestAStepHangsOffTheEntryItWasStartedUnder(t *testing.T) {
	s := openTestStore(t)
	span, err := s.CreateTask("book the four stays", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := s.OpenEntry(EntryInput{
		Title: "The four stays are booked", Carrier: "the loop", TaskID: span.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	early, err := s.AddStep(StepInput{TaskID: span.ID, Kind: KindLoop,
		Title: "book the four stays", Brief: "the ask"})
	if err != nil {
		t.Fatal(err)
	}
	if early.EntryID != "" {
		t.Fatalf("a step nothing stamped carries %q", early.EntryID)
	}
	first, err := s.AddStep(StepInput{TaskID: span.ID, EntryID: entry.ID,
		Kind: KindWorker, Title: "Aviemore", Brief: "find the room"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddStep(StepInput{TaskID: span.ID, EntryID: " " + entry.ID + " ",
		Kind: KindWorker, Title: "Skye", Brief: "find the room"})
	if err != nil {
		t.Fatal(err)
	}
	if first.EntryID != entry.ID || second.EntryID != entry.ID {
		t.Fatalf("stamps: %q and %q, want %s", first.EntryID, second.EntryID, entry.ID)
	}
	read, err := s.GetStep(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.EntryID != entry.ID {
		t.Fatalf("read back as %q, want %s", read.EntryID, entry.ID)
	}

	under, err := s.ListStepsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) != 2 || under[0].ID != first.ID || under[1].ID != second.ID {
		t.Fatalf("under %s: %+v", entry.ID, ids(under))
	}
	all, err := s.ListSteps(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("the span has %+v", ids(all))
	}

	other, err := s.OpenEntry(EntryInput{Title: "The flights are booked", TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{other.ID, "", "   ", "entry-01JBNOTHING"} {
		steps, err := s.ListStepsFor(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 0 {
			t.Errorf("ListStepsFor(%q) gave %+v", id, ids(steps))
		}
	}

	if _, err := s.CloseEntry(entry.ID, EntryCompleted, "all four booked"); err != nil {
		t.Fatal(err)
	}
	settled, err := s.ListStepsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settled) != 2 {
		t.Fatalf("after the settle: %+v", ids(settled))
	}
}

func ids(steps []Step) []string {
	out := []string{}
	for _, step := range steps {
		out = append(out, step.ID)
	}
	return out
}
