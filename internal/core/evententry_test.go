package core

import (
	"testing"

	"errata-agent/internal/store"
)

func TestTheEventsOfARunNameTheEntryItsSpanHasStanding(t *testing.T) {
	c := loop(t)
	cancelled := func(goal string, owed ...string) (store.Task, store.Event) {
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
		event, err := c.Store.FirstEventOfType(span.ID, EventTaskCancelled)
		if err != nil {
			t.Fatal(err)
		}
		return span, event
	}

	if _, none := cancelled("book the four stays"); none.EntryID != "" {
		t.Errorf("an event of a span that owes nothing carries %q", none.EntryID)
	}

	span, one := cancelled("book the flights", "The flights are booked")
	entries, err := c.Store.OpenEntriesFor(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the span owes %d things", len(entries))
	}
	entry := entries[0]
	if one.EntryID != entry.ID {
		t.Errorf("task.cancelled stamped %q, want %s", one.EntryID, entry.ID)
	}
	under, err := c.Store.EventsForEntry(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) == 0 {
		t.Fatalf("nothing is on %s's log", entry.ID)
	}
	span2, err := c.Store.EventsForTask(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range span2 {

		if e.EntryID != entry.ID {
			t.Errorf("%s of %s stamped %q, want %s", e.Type, span.ID, e.EntryID, entry.ID)
		}
	}

	if _, several := cancelled("sort the insurance",
		"The claim is filed", "The excess is refunded"); several.EntryID != "" {
		t.Errorf("an event of a span owing two things carries %q", several.EntryID)
	}
}
