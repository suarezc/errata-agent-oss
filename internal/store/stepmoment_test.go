package store

import (
	"testing"
	"time"
)

func stampMoment(t *testing.T, s *Store, stepID, moment string) Step {
	t.Helper()
	if _, err := s.q.Exec("UPDATE steps SET moment = ? WHERE id = ?", moment, stepID); err != nil {
		t.Fatal(err)
	}
	step, err := s.GetStep(stepID)
	if err != nil {
		t.Fatal(err)
	}
	return step
}

func TestAStepKeepsTheMomentItIsFor(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("send me a message at 5:20", Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	plain, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Say it", Brief: "you got this",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Moment != nil {
		t.Errorf("a step written now carries %v", *plain.Moment)
	}

	moment := "2026-09-08T21:20:00Z"
	stamped := stampMoment(t, s, plain.ID, moment)
	if stamped.Moment == nil || *stamped.Moment != moment {
		t.Fatalf("read back = %v, want %s", stamped.Moment, moment)
	}
}

func TestDueStepsGivesAConsequentialStepItsLeadAndNothingElseOne(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("two tickets at ten, and tell me at ten", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	ten := time.Date(2026, 9, 19, 10, 0, 0, 0, time.UTC)
	lead := 5 * time.Minute
	browserStep, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Buy them", Brief: "b",
		Consequential: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	browserStep = stampMoment(t, s, browserStep.ID, ten.Format(time.RFC3339))
	writerStep, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Say it", Brief: "b",
	})
	if err != nil {
		t.Fatal(err)
	}
	writerStep = stampMoment(t, s, writerStep.ID, ten.Format(time.RFC3339))
	if _, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "No moment", Brief: "b",
	}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		now  time.Time
		want []string
	}{
		{"an hour before", ten.Add(-time.Hour), nil},
		{"a minute before the lead", ten.Add(-6 * time.Minute), nil},
		{"inside the lead", ten.Add(-4 * time.Minute), []string{browserStep.ID}},
		{"at the moment", ten, []string{browserStep.ID, writerStep.ID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			due, err := s.DueSteps(c.now, lead)
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, step := range due {
				got = append(got, step.ID)
			}
			if len(got) != len(c.want) {
				t.Fatalf("due = %v, want %v", got, c.want)
			}
			for i, id := range c.want {
				if got[i] != id {
					t.Fatalf("due = %v, want %v", got, c.want)
				}
			}
		})
	}

	if _, err := s.ClaimStep(writerStep.ID); err != nil {
		t.Fatal(err)
	}
	due, err := s.DueSteps(ten, lead)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != browserStep.ID {
		t.Errorf("due after the claim = %+v", due)
	}
}
