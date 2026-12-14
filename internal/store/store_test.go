package store

import (
	"strings"
	"testing"
	"time"
)

// openTestStore opens an empty record.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestAStepIsClaimedOnlyOnce(t *testing.T) {
	s := openTestStore(t)
	task, _ := s.CreateTask("goal", Constraints{})
	step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "read", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ClaimStep(step.ID)
	if err != nil || !first {
		t.Fatalf("first claim = %v, %v — want true", first, err)
	}
	second, err := s.ClaimStep(step.ID)
	if err != nil || second {
		t.Fatalf("second claim = %v, %v — want false", second, err)
	}
}

func TestCancelSkipsWhatIsUnclaimed(t *testing.T) {
	s := openTestStore(t)
	task, _ := s.CreateTask("goal", Constraints{})
	running, _ := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "a", Brief: "b"})
	waiting, _ := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "c", Brief: "d"})
	if _, err := s.ClaimStep(running.ID); err != nil {
		t.Fatal(err)
	}
	skipped, err := s.SkipPendingSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1", skipped)
	}
	held, _ := s.GetStep(running.ID)
	if held.Status != StepClaimed {
		t.Errorf("in-flight step = %s, want it left to land", held.Status)
	}
	left, _ := s.GetStep(waiting.ID)
	if left.Status != StepSkipped {
		t.Errorf("unclaimed step = %s, want skipped", left.Status)
	}
}

func TestACredentialIsNeverSelectedBackByAccident(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.SetNamedAccount("adspend", "adspend", "Ad account", "super-secret-value"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Host != "adspend" {
		t.Fatalf("credentials = %+v", list)
	}
	login, found, err := s.NamedLogin("adspend")
	if err != nil || !found {
		t.Fatalf("NamedLogin = %v, %v", found, err)
	}
	if login.Password != "super-secret-value" {
		t.Errorf("unsealed = %q", login.Password)
	}
}

func TestTheAmendmentsOnARecordReadBackOldestFirst(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("send the supplier the delay note", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append("task.created", EventIDs{TaskID: task.ID},
		map[string]any{"goal": task.Goal}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct{ what, when string }{
		{"Cc it to alex@example.com", "Thursday, 12:40 AM"},
		{"make it two pallets", "Thursday, 12:44 AM"},
	} {
		if err := s.Append(EventTaskAmended, EventIDs{TaskID: task.ID},
			map[string]any{"change": change.what, "when": change.when, "via": "channel"}); err != nil {
			t.Fatal(err)
		}
	}

	all, err := s.AmendmentsAfter(task.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Change != "Cc it to alex@example.com" ||
		all[1].Change != "make it two pallets" || all[1].When != "Thursday, 12:44 AM" ||
		all[0].Via != "channel" {
		t.Fatalf("every amendment = %+v", all)
	}

	after, err := s.AmendmentsAfter(task.ID, all[0].EventID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].Change != "make it two pallets" {
		t.Fatalf("amendments after the first = %+v", after)
	}

	events, err := s.EventsForTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Type != "task.created" ||
		events[1].Type != EventTaskAmended {
		t.Fatalf("events = %+v", events)
	}
	if !strings.Contains(string(events[0].Payload), "send the supplier the delay note") ||
		strings.Contains(string(events[0].Payload), "Amended") {
		t.Errorf("the original goal is not on the record: %s", events[0].Payload)
	}

	quiet, err := s.CreateTask("book the table", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if none, err := s.AmendmentsAfter(quiet.ID, 0); err != nil || len(none) != 0 {
		t.Errorf("an unamended task = %+v, %v", none, err)
	}
}

func TestAScheduledTaskIsFoundByItsMoment(t *testing.T) {
	s := openTestStore(t)
	moment := time.Date(2026, 9, 9, 10, 0, 0, 0, time.UTC)
	task, err := s.AddTask(TaskInput{
		Goal: "send me a message at 6am", Status: TaskScheduled,
		NotBefore: moment.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != TaskScheduled || after.NotBefore == nil ||
		*after.NotBefore != moment.Format(time.RFC3339) {
		t.Fatalf("task = %s, %v", after.Status, after.NotBefore)
	}
	due, err := s.DueTasks(moment)
	if err != nil || len(due) != 1 || due[0].ID != task.ID {
		t.Fatalf("due = %+v, %v", due, err)
	}

	started, err := s.StartScheduled(task.ID)
	if err != nil || !started {
		t.Fatalf("started = %v, %v", started, err)
	}
	if again, err := s.StartScheduled(task.ID); err != nil || again {
		t.Fatalf("started twice = %v, %v", again, err)
	}
}
