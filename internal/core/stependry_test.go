package core

import (
	"context"
	"testing"

	"errata-agent/internal/store"
)

func TestAStepIsStampedWithTheOneEntryItsSpanHasStanding(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	add := func(title string) store.Step {
		t.Helper()
		step, err := c.Store.AddStep(store.StepInput{
			TaskID: span.ID, EntryID: c.entryUnder(span.ID),
			Kind: store.KindWorker, Title: title, Brief: "find the room"})
		if err != nil {
			t.Fatal(err)
		}
		return step
	}
	owe := func(title string) store.Entry {
		t.Helper()
		entry, err := c.Store.OpenEntry(store.EntryInput{Title: title, TaskID: span.ID})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}

	if early := add("Aviemore"); early.EntryID != "" {
		t.Fatalf("a step of a span that owes nothing carries %q", early.EntryID)
	}

	other, err := c.Store.CreateTask("something else", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The flights are booked", TaskID: other.ID}); err != nil {
		t.Fatal(err)
	}
	if elsewhere := add("Skye"); elsewhere.EntryID != "" {
		t.Fatalf("another span's entry stamped this span's step: %q", elsewhere.EntryID)
	}

	stays := owe("The four stays are booked")
	under := add("Ullapool")
	if under.EntryID != stays.ID {
		t.Fatalf("stamped %q, want %s", under.EntryID, stays.ID)
	}

	ferries := owe("The ferries are booked")
	if amid := add("Mallaig"); amid.EntryID != "" {
		t.Fatalf("a span owing two things stamped %q", amid.EntryID)
	}

	if _, err := c.Store.CloseEntry(ferries.ID, store.EntryCompleted, "booked"); err != nil {
		t.Fatal(err)
	}
	last := add("Oban")
	if last.EntryID != stays.ID {
		t.Fatalf("stamped %q, want %s", last.EntryID, stays.ID)
	}

	done, err := c.Store.ListStepsFor(stays.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 2 || done[0].ID != under.ID || done[1].ID != last.ID {
		t.Fatalf("under %s: %+v", stays.ID, done)
	}
}

func TestASpawnedWorkerNamesTheEntryItWorksOff(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The four stays are booked", Carrier: "the loop", TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.Spawn(context.Background(), span.ID, "", "Aviemore", "find the room")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	step, err := c.Store.GetStep(id)
	if err != nil {
		t.Fatal(err)
	}
	if step.EntryID != entry.ID {
		t.Fatalf("the worker carries %q, want %s", step.EntryID, entry.ID)
	}

	under, err := c.Store.ListStepsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, one := range under {
		if one.ID == id {
			found = true
		}
	}
	if !found {
		t.Fatalf("the worker is not under %s: %+v", entry.ID, under)
	}
}
