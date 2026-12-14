package store

import "testing"

func TestAnEventIsStampedWithTheEntryItsSpanHasStanding(t *testing.T) {
	s := openTestStore(t)
	span, err := s.CreateTask("book the four stays", Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Append("task.created", EventIDs{TaskID: span.ID},
		map[string]any{"goal": "book the four stays"}); err != nil {
		t.Fatal(err)
	}

	entry, err := s.OpenEntry(EntryInput{
		Title: "The four stays are booked", Carrier: "the loop", TaskID: span.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append("model.called", EventIDs{TaskID: span.ID, StepID: "step-01JBONE"},
		map[string]any{"role": "loop"}); err != nil {
		t.Fatal(err)
	}
	id, err := s.AppendID("tool.called", EventIDs{TaskID: span.ID}, map[string]any{"name": "open"})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Append("owner.updated", EventIDs{}, map[string]any{"what": "the name"}); err != nil {
		t.Fatal(err)
	}

	events, err := s.EventsForTask(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("the span's log is %d events", len(events))
	}
	if events[0].EntryID != "" {
		t.Errorf("the event written before the entry carries %q", events[0].EntryID)
	}
	if events[1].EntryID != entry.ID || events[2].EntryID != entry.ID {
		t.Errorf("stamps: %q and %q, want %s",
			events[1].EntryID, events[2].EntryID, entry.ID)
	}

	one, err := s.EventAt(id)
	if err != nil {
		t.Fatal(err)
	}
	if one.EntryID != entry.ID {
		t.Errorf("EventAt read %q, want %s", one.EntryID, entry.ID)
	}
	all, err := s.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if last := all[len(all)-1]; last.Type != "owner.updated" || last.EntryID != "" {
		t.Errorf("an event of no span is %+v", last)
	}

	under, err := s.EventsForEntry(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) != 2 || under[0].Type != "model.called" || under[1].Type != "tool.called" {
		t.Fatalf("under %s: %+v", entry.ID, eventTypes(under))
	}

	other, err := s.OpenEntry(EntryInput{Title: "The flights are booked"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{other.ID, "", "   ", "entry-01JBNOTHING"} {
		found, err := s.EventsForEntry(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 0 {
			t.Errorf("EventsForEntry(%q) gave %+v", id, eventTypes(found))
		}
	}

	if _, err := s.CloseEntry(entry.ID, EntryCompleted, "all four booked"); err != nil {
		t.Fatal(err)
	}
	settled, err := s.EventsForEntry(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settled) != 2 {
		t.Fatalf("after the settle: %+v", eventTypes(settled))
	}
}

func TestOneEntryStampsAnEventAndSeveralStampNone(t *testing.T) {
	s := openTestStore(t)
	feedback := func(goal string, owed ...string) Event {
		t.Helper()
		span, err := s.CreateTask(goal, Constraints{})
		if err != nil {
			t.Fatal(err)
		}
		for _, title := range owed {
			if _, err := s.OpenEntry(EntryInput{Title: title, TaskID: span.ID}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.FeedbackOnTask(span.ID, "that was the wrong hotel", "today", "whatsapp"); err != nil {
			t.Fatal(err)
		}
		events, err := s.TaskEventsOfType(span.ID, EventTaskFeedback)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 {
			t.Fatalf("%s wrote %d feedback events", span.ID, len(events))
		}
		return events[0]
	}

	if none := feedback("book the four stays"); none.EntryID != "" {
		t.Errorf("a span that owes nothing stamped %q", none.EntryID)
	}
	one := feedback("book the flights", "The flights are booked")
	if one.EntryID == "" {
		t.Error("a span owing one thing stamped nothing")
	}
	if under, err := s.EventsForEntry(one.EntryID); err != nil || len(under) != 1 {
		t.Errorf("EventsForEntry(%s) = %+v, %v", one.EntryID, under, err)
	}
	if several := feedback("sort the insurance",
		"The claim is filed", "The excess is refunded"); several.EntryID != "" {
		t.Errorf("a span owing two things stamped %q — no reading says which",
			several.EntryID)
	}
}

func TestAnEventWrittenBeforeTheColumnReadsBackEmpty(t *testing.T) {
	s := openTestStore(t)
	span, err := s.CreateTask("book the four stays", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenEntry(EntryInput{Title: "The four stays are booked",
		TaskID: span.ID}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.q.Exec(
		`INSERT INTO events (task_id, type, payload, at) VALUES (?, ?, ?, ?)`,
		span.ID, "task.created", `{"goal":"book the four stays"}`, now()); err != nil {
		t.Fatal(err)
	}
	events, err := s.EventsForTask(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("the span's log is %+v", eventTypes(events))
	}
	if events[0].EntryID != "" {
		t.Errorf("an old row reads back as %q", events[0].EntryID)
	}
	if events[0].Type != "task.created" || events[0].TaskID == nil || *events[0].TaskID != span.ID {
		t.Errorf("the old row is otherwise %+v", events[0])
	}
}

func eventTypes(events []Event) []string {
	out := []string{}
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}
