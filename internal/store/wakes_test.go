package store

import (
	"testing"
	"time"
)

func TestAWakeIsDueReArmsAndIsClaimedOnce(t *testing.T) {
	s := openTestStore(t)
	base := time.Date(2026, 9, 19, 11, 0, 0, 0, time.UTC)
	seven := time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC)
	wake, err := s.AddWake(WakeInput{Kind: WakeClock, At: seven, Every: "24h",
		ThresholdMin: 60, Prompt: "Remind him to take his pills.",
		Trigger: "he has not said he took them today"})
	if err != nil {
		t.Fatal(err)
	}
	if wake.ID[:5] != "wake-" || !wake.Standing() || wake.At != Stamp(seven) {
		t.Fatalf("set as %+v", wake)
	}

	if due, err := s.DueWakes(base); err != nil || len(due) != 0 {
		t.Fatalf("due before the moment: %+v (%v)", due, err)
	}
	standing, err := s.StandingWakes()
	if err != nil || len(standing) != 1 || standing[0].Trigger == "" {
		t.Fatalf("standing: %+v (%v)", standing, err)
	}
	due, err := s.DueWakes(seven.Add(time.Minute))
	if err != nil || len(due) != 1 || due[0].ID != wake.ID {
		t.Fatalf("due at the moment: %+v (%v)", due, err)
	}

	next := seven.AddDate(0, 0, 1)
	fired, err := s.FireWake(wake.ID, seven, next)
	if err != nil || !fired {
		t.Fatalf("the first fire was not claimed: %v (%v)", fired, err)
	}
	again, err := s.FireWake(wake.ID, seven, next)
	if err != nil || again {
		t.Fatalf("a second tick claimed the same fire: %v (%v)", again, err)
	}

	armed, err := s.GetWake(wake.ID)
	if err != nil {
		t.Fatal(err)
	}
	if armed.At != Stamp(next) || armed.LastFired == "" || !armed.Standing() {
		t.Fatalf("after the fire: %+v", armed)
	}
	if due, _ := s.DueWakes(seven.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("a re-armed wake is due again the same day: %+v", due)
	}
}

func TestAOneShotEndsItselfAndAnUnwakeKeepsTheRow(t *testing.T) {
	s := openTestStore(t)
	at := time.Date(2026, 11, 3, 15, 0, 0, 0, time.UTC)
	once, err := s.AddWake(WakeInput{Kind: WakeExact, At: at,
		Prompt: "Tell him the ballots are counted."})
	if err != nil {
		t.Fatal(err)
	}
	fired, err := s.FireWake(once.ID, at, time.Time{})
	if err != nil || !fired {
		t.Fatalf("the one-shot did not fire: %v (%v)", fired, err)
	}
	ended, err := s.GetWake(once.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Standing() || ended.At != Stamp(at) || ended.LastFired == "" {
		t.Fatalf("after its one fire: %+v", ended)
	}
	if due, _ := s.DueWakes(at.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("an ended wake is still due: %+v", due)
	}
	if again, _ := s.FireWake(once.ID, at, time.Time{}); again {
		t.Error("an ended wake fired a second time")
	}

	standing, err := s.AddWake(WakeInput{Kind: WakeCadence, At: at, Every: "2h",
		Prompt: "Check the build."})
	if err != nil {
		t.Fatal(err)
	}
	off, err := s.EndWake(standing.ID)
	if err != nil || off.Ended == "" {
		t.Fatalf("unwake left %+v (%v)", off, err)
	}
	if _, err := s.GetWake(standing.ID); err != nil {
		t.Errorf("the row was not kept: %v", err)
	}
	if on, _ := s.StandingWakes(); len(on) != 0 {
		t.Errorf("still on the clock: %+v", on)
	}
	if _, err := s.EndWake(standing.ID); err == nil {
		t.Error("a wake that had already ended was ended again")
	}
	if _, err := s.GetWake("wake-nothing"); err == nil {
		t.Error("an id nobody minted was found")
	}
}

func TestAWakeSurvivesARestartMidWait(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC)
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	wake, err := first.AddWake(WakeInput{Kind: WakeClock, At: at, Every: "24h",
		Prompt: "Remind him to take his pills."})
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	due, err := second.DueWakes(at.Add(time.Minute))
	if err != nil || len(due) != 1 || due[0].ID != wake.ID ||
		due[0].Prompt != "Remind him to take his pills." {
		t.Fatalf("after the restart: %+v (%v)", due, err)
	}
}
