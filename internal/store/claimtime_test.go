package store

import "testing"

func TestAReopenedStepKeepsItsFirstClaimTime(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("book the stay", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "Book it", Brief: "book"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClaimStep(step.ID); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	first := "2026-09-05T03:56:00Z"
	if _, err := s.q.Exec("UPDATE steps SET claimed_at = ? WHERE id = ?", first, step.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStep(step.ID, StepProposal, "held at the button", ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ReopenStep(step.ID, StepProposal); err != nil || !ok {
		t.Fatalf("reopen: %v %v", ok, err)
	}
	if ok, err := s.ClaimStep(step.ID); err != nil || !ok {
		t.Fatalf("second claim: %v %v", ok, err)
	}
	got, err := s.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClaimedAt == nil || *got.ClaimedAt != first {
		t.Errorf("claimed_at after resume = %v, want the first claim %q", got.ClaimedAt, first)
	}
	if got.FinishedAt != nil {
		t.Errorf("finished_at after resume = %q, want cleared", *got.FinishedAt)
	}

	if err := s.FinishStep(step.ID, StepFailed, "no", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryStep(step.ID, "try again"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClaimStep(step.ID); err != nil || !ok {
		t.Fatalf("retry claim: %v %v", ok, err)
	}
	got, _ = s.GetStep(step.ID)
	if got.ClaimedAt == nil || *got.ClaimedAt == first {
		t.Errorf("claimed_at after retry = %v, want a new time", got.ClaimedAt)
	}
}
