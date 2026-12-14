package store

import (
	"errors"
	"strings"
	"testing"
)

func TestTheOnePagerIsNotOneOfTheSubjects(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	trip, err := s.CreateStandingDocument(StandingInput{
		Title: "New York trip", Brief: "NYC in October",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(KindOnePager); !errors.Is(err, ErrNotFound) {
		t.Errorf("a database that has written no one-pager answered %v", err)
	}

	onePager, changed, err := s.WriteIndex(KindOnePager, "- The calendar is shared (t73)")
	if err != nil || !changed {
		t.Fatalf("write = %v, %v", changed, err)
	}
	if onePager.Kind != KindOnePager || onePager.Title != OnePagerTitle || onePager.Version != 1 {
		t.Fatalf("the one-pager = %+v", onePager)
	}

	for name, list := range map[string]func() ([]StandingDocument, error){
		"window": func() ([]StandingDocument, error) {
			return s.StandingWindow(StandingWindowSize)
		}, "all": s.ListStandingDocuments,
	} {
		t.Run(name, func(t *testing.T) {
			documents, err := list()
			if err != nil {
				t.Fatal(err)
			}
			if len(documents) != 1 || documents[0].ID != trip.ID {
				t.Errorf("the subjects = %+v, want the trip alone", documents)
			}
		})
	}

	again, changed, err := s.WriteIndex(KindOnePager, "- The calendar is shared (t73)")
	if err != nil || changed || again.Version != 1 {
		t.Errorf("an index rewritten into itself = %+v, %v, %v", again, changed, err)
	}
	moved, changed, err := s.WriteIndex(KindOnePager,
		"- The calendar is shared, and so is the drive (t73, t81)")
	if err != nil || !changed || moved.Version != 2 {
		t.Errorf("a rewritten index = %+v, %v, %v", moved, changed, err)
	}
	if moved.ID != onePager.ID {
		t.Errorf("a second index was opened: %s then %s", onePager.ID, moved.ID)
	}
}

func TestFeedbackGoesOnTheGoalAndOnTheRecord(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	task, err := s.CreateTask("set five reminders for the Japan trip", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	said := "those are on your calendar, not mine — they're useless to me"
	after, err := s.FeedbackOnTask(task.ID, said, "Sep 9 01:05", "whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after.Goal, said) {
		t.Errorf("the goal does not carry what the owner said:\n%s", after.Goal)
	}
	if !strings.Contains(after.Goal, "The owner said afterwards") {
		t.Errorf("the goal reads feedback as something else:\n%s", after.Goal)
	}

	if strings.Contains(after.Goal, "\n\nAmended ") {
		t.Errorf("feedback was written as an amendment:\n%s", after.Goal)
	}
	all, err := s.FeedbackOn(task.ID)
	if err != nil || len(all) != 1 || all[0] != said {
		t.Errorf("the record's feedback = %v, %v", all, err)
	}
	if none, err := s.FeedbackOn("t-nothing"); err != nil || len(none) != 0 {
		t.Errorf("a task nobody said anything about = %v, %v", none, err)
	}
}
