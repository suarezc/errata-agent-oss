package store

import (
	"testing"
	"time"
)

const doubledText = "I’m checking this in the main thread, not with a browser worker."

func at(t *testing.T, stamp string) func() time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		t.Fatal(err)
	}
	return func() time.Time { return when }
}

func createTask(t *testing.T, s *Store, goal string) string {
	t.Helper()
	task, err := s.CreateTask(goal, Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// writeDoubled writes an unsent copy and the sent row it doubles.
func writeDoubled(t *testing.T, s *Store, task, ghostAt, sentAt string) (int64, int64) {
	t.Helper()
	was := Now
	t.Cleanup(func() { Now = was })
	Now = at(t, ghostAt)
	ghost, err := s.AppendMessage(MessageEvents.Outbound, EventIDs{TaskID: task},
		map[string]any{"chars": 65, "kind": "message", "part": 1, "parts": 1, "sid": "",
			"taskId": task, "text": doubledText},
		MessageInput{Channel: "whatsapp", Author: AuthorAgent, Body: doubledText, TaskID: task})
	if err != nil {
		t.Fatal(err)
	}
	Now = at(t, sentAt)
	sent, err := s.AppendMessage(MessageEvents.Outbound, EventIDs{TaskID: task},
		map[string]any{"channel": "imessage", "chars": 65, "chatId": "chat-1",
			"kind": "message", "messageId": "message-1", "part": 1, "parts": 1,
			"taskId": task, "text": doubledText},
		MessageInput{Channel: "imessage", Author: AuthorAgent, Body: doubledText, TaskID: task})
	if err != nil {
		t.Fatal(err)
	}
	return ghost, sent
}

func TestAnUnsentWhatsAppCopyIsSkippedByEveryReader(t *testing.T) {
	s := openTestStore(t)
	task := createTask(t, s, "find a shoe deodorizer")
	ghost, sent := writeDoubled(t, s, task,
		"2026-09-22T05:30:19.756Z", "2026-09-22T05:30:19.872Z")

	events, err := s.EventsOfType(MessageEvents.Outbound, 10)
	if err != nil {
		t.Fatal(err)
	}
	kept := s.WithoutDoubles(events)
	if len(kept) != 1 || kept[0].ID != sent {
		t.Errorf("kept = %+v, want only event %d of %d and %d", kept, sent, ghost, sent)
	}

	rows, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Channel != "imessage" {
		t.Errorf("messages = %+v", rows)
	}
	found, err := s.SearchMessages([]string{"browser"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Channel != "imessage" {
		t.Errorf("searched messages = %+v", found)
	}

	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	hits, err := s.SearchRecord([]string{"browser"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Key() != messageKey(sent) {
		t.Errorf("record hits = %+v", hits)
	}

	all, err := s.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 2 {
		t.Error("a reader removed a row from the record")
	}
}

func TestACopyWithNoTwinWithinASecondIsKept(t *testing.T) {
	s := openTestStore(t)
	task := createTask(t, s, "find a shoe deodorizer")
	writeDoubled(t, s, task, "2026-09-24T17:53:02.206Z", "2026-09-24T17:53:04.486Z")

	events, err := s.EventsOfType(MessageEvents.Outbound, 10)
	if err != nil {
		t.Fatal(err)
	}
	if kept := s.WithoutDoubles(events); len(kept) != 2 {
		t.Errorf("kept = %d events, want both", len(kept))
	}
	one, _ := SaidOfEvent(events[1])
	two, _ := SaidOfEvent(events[0])
	if !one.Unsent || !two.Carried || Doubled(two, []Said{one}) {
		t.Errorf("the rule read %+v and %+v", one, two)
	}
}
