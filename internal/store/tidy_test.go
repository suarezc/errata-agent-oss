package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAHandEditIsRecordedBeforeAWriteReplacesIt(t *testing.T) {
	needGit(t)
	s := openTestStore(t)
	d, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "Dec 3 to 17."})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Day 2026-09-22"); err != nil {
		t.Fatal(err)
	}
	path := "workstreams/japan-trip.md"
	edited := strings.Replace(memoryFile(t, s, path), "Dec 3 to 17.",
		"Dec 3 to 17. Only carry-on bags.", 1)
	if err := os.WriteFile(filepath.Join(s.DataDir(), MemoryDir, path), []byte(edited),
		0o600); err != nil {
		t.Fatal(err)
	}
	notes := "Dec 3 to 18."
	if _, _, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	events := eventsOf(t, s, EventStandingHandEdited)
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), "Only carry-on bags.") ||
		!strings.Contains(string(events[0].Payload), `"overwritten":true`) {
		t.Errorf("the hand edit was not recorded before the write: %v", events)
	}
}

func TestAHandEditOfAPreferenceFileIsReadBackAsTheOwners(t *testing.T) {
	needGit(t)
	s := openTestStore(t)
	if _, _, err := s.WritePreferenceFile(PreferenceFile{ID: "food",
		Text: "Stated by [[user]].\n\nNever book seafood."}); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Day 2026-09-22"); err != nil {
		t.Fatal(err)
	}
	if back, _ := s.ReadBackEdits(); len(back) != 0 {
		t.Fatalf("a committed file was read back as an edit")
	}
	if events := eventsOf(t, s, EventPreferencesHandEdited); len(events) != 0 {
		t.Fatalf("a committed file was recorded as a hand edit: %v", events)
	}
	path := filepath.Join(s.PreferenceRoot(), "food.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(string(raw)+"\nShellfish is fine.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadBackEdits(); err != nil {
		t.Fatal(err)
	}
	events := eventsOf(t, s, EventPreferencesHandEdited)
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), "Shellfish is fine.") ||
		!strings.Contains(string(events[0].Payload), `"was":"`) {
		t.Errorf("hand edits = %v", events)
	}
	if got := commits(t, s); got[0] != "Owner: "+PreferencesDir+"/food.md edited by hand" {
		t.Errorf("commits = %v", got)
	}
	if _, err := s.ReadBackEdits(); err != nil {
		t.Fatal(err)
	}
	if events := eventsOf(t, s, EventPreferencesHandEdited); len(events) != 1 {
		t.Errorf("the edit was recorded twice: %v", events)
	}
}
