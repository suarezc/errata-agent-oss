package core

import (
	"context"
	"testing"

	"errata-agent/internal/store"
)

func TestAnArtifactIsStampedWithTheOneEntryItsSpanHasStanding(t *testing.T) {
	c := loop(t)

	report := func(goal string, owed ...string) (store.Task, store.Artifact) {
		t.Helper()
		span, err := c.Store.CreateTask(goal, store.Constraints{})
		if err != nil {
			t.Fatal(err)
		}
		for _, title := range owed {
			if _, err := c.Store.OpenEntry(store.EntryInput{
				Title: title, TaskID: span.ID}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.Cancel(span.ID); err != nil {
			t.Fatal(err)
		}
		c.Wait()
		artifacts, err := c.Store.ListArtifacts(span.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range artifacts {
			if a.Kind == store.KindReport {
				return span, a
			}
		}
		t.Fatalf("%s wrote no report: %+v", span.ID, artifacts)
		return store.Task{}, store.Artifact{}
	}

	if _, none := report("book the four stays"); none.EntryID != "" {
		t.Errorf("an artifact of a span that owes nothing carries %q", none.EntryID)
	}

	span, one := report("book the flights", "The flights are booked")
	entries, err := c.Store.OpenEntriesFor(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the span owes %d things", len(entries))
	}
	if one.EntryID != entries[0].ID {
		t.Errorf("stamped %q, want %s", one.EntryID, entries[0].ID)
	}

	under, err := c.Store.ListArtifactsFor(entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) != 1 || under[0].ID != one.ID {
		t.Errorf("under %s: %+v", entries[0].ID, under)
	}

	_, several := report("book the whole trip",
		"The four stays are booked", "The ferries are booked")
	if several.EntryID != "" {
		t.Errorf("a span owing two things stamped %q", several.EntryID)
	}

	elsewhere, err := c.Store.CreateTask("something else", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The car is returned", TaskID: elsewhere.ID}); err != nil {
		t.Fatal(err)
	}
	if _, apart := report("book the train"); apart.EntryID != "" {
		t.Errorf("another span's entry stamped this span's artifact: %q", apart.EntryID)
	}
}

func TestTheWordsARunEndsOnNameTheEntryItWorkedUnder(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("say where the minigolf is", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The owner knows where the minigolf is", Carrier: "the loop",
		TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	artifacts, err := c.Store.ListArtifacts(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	wrote := false
	for _, a := range artifacts {
		if a.Kind != store.KindDigest {
			continue
		}
		wrote = true
		if a.EntryID != entry.ID {
			t.Errorf("the words carry %q, want %s", a.EntryID, entry.ID)
		}
	}
	if !wrote {
		t.Fatalf("the run wrote nothing: %+v", artifacts)
	}
	under, err := c.Store.ListArtifactsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) == 0 {
		t.Fatalf("nothing is under %s", entry.ID)
	}
}
