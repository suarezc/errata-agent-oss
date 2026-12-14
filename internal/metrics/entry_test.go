package metrics

import (
	"errors"
	"testing"

	"errata-agent/internal/store"
)

func TestTheRollupAnswersToALedgerEntry(t *testing.T) {
	db := opened(t)
	task, err := db.CreateTask("Book the room at the test site.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
		Title: "Book it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(step.ID, store.StepDone, "Booked.", ""); err != nil {
		t.Fatal(err)
	}
	entry, err := db.OpenEntry(store.EntryInput{
		Title: "The room is booked", Carrier: "the loop", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	out, err := ForEntry(db, entry.ID)
	if err != nil {
		t.Fatal(err)
	}

	if out.ID != task.ID || out.Steps != 1 {
		t.Fatalf("the entry's rollup = %+v, want %s whole", out, task.ID)
	}
	if got, err := SpanOfEntry(db, entry.ID); err != nil || got != task.ID {
		t.Fatalf("the entry's span = %q, %v", got, err)
	}

	all, err := All(db, Options{Entry: entry.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != task.ID {
		t.Fatalf("?entry= answered with %+v", all)
	}

	if _, err := db.CloseEntry(entry.ID, store.EntryCompleted, "booked"); err != nil {
		t.Fatal(err)
	}
	if out, err := ForEntry(db, entry.ID); err != nil || out.ID != task.ID {
		t.Fatalf("a settled entry's rollup = %+v, %v", out, err)
	}
}

func TestAnEntryWithNoSpanCountsNothing(t *testing.T) {
	db := opened(t)
	entry, err := db.OpenEntry(store.EntryInput{Title: "Ask about the lease"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{entry.ID, "e404"} {
		if _, err := ForEntry(db, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ForEntry(%s) = %v, want not found", id, err)
		}
		all, err := All(db, Options{Entry: id})
		if err != nil || len(all) != 0 {
			t.Errorf("All(entry %s) = %+v, %v, want nothing", id, all, err)
		}
	}
}
