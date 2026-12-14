package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const seedNotes = "I prefer Cinemark. No seafood. My partner is Dana."

func seededTheOldWay(t *testing.T, touch func(*Store)) string {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{Name: "Alex Rivera", Notes: seedNotes}
	if _, err := s.CreateStandingDocument(StandingInput{
		ID: OwnerID, Title: owner.Name, Kind: KindPerson,
		Aliases: ownerAliases(owner), Notes: strings.TrimSpace(owner.Notes),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpdateOwner(OwnerUpdate{Name: ptr(owner.Name), Notes: ptr(owner.Notes)}); err != nil {
		t.Fatal(err)
	}
	if row, err := s.GetStandingDocument(OwnerID); err != nil || row.Notes != seedNotes ||
		row.Version != 1 {
		t.Fatalf("the old path did not seed version 1: %+v (%v)", row, err)
	}
	if touch != nil {
		touch(s)
	}
	s.Close()
	return dir
}

func reopen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestANewOwnerDocumentIsNotSeededFromTheProfile(t *testing.T) {
	s := openTestStore(t)
	if _, _, err := s.UpdateOwner(OwnerUpdate{Name: ptr("Alex Rivera"),
		Notes: ptr(seedNotes)}); err != nil {
		t.Fatal(err)
	}
	if row, err := s.GetStandingDocument(OwnerID); err != nil || row.Notes != "" {
		t.Errorf("a new owner document was seeded from the profile: %q (%v)", row.Notes, err)
	}
}

func TestTheProfileSeedLeavesTheOwnerFileOnceAndOnlyOnce(t *testing.T) {
	dir := seededTheOldWay(t, nil)
	s := reopen(t, dir)
	row, err := s.GetStandingDocument(OwnerID)
	if err != nil || row.Notes != "" || row.Version != 2 {
		t.Fatalf("the seeded owner row = %q version %d (%v)", row.Notes, row.Version, err)
	}
	events := eventsOf(t, s, EventStandingUpdated)
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), `"was":"`+seedNotes+`"`) ||
		events[0].StandingID == nil || *events[0].StandingID != OwnerID {
		t.Fatalf("standing.updated events = %v", events)
	}
	if s.treeOn() && strings.Contains(memoryFile(t, s, OwnerFile), seedNotes) {
		t.Errorf("the owner file still carries the profile's notes")
	}
	s.Close()
	again := reopen(t, dir)
	if n := len(eventsOf(t, again, EventStandingUpdated)); n != 1 {
		t.Errorf("a second open wrote %d standing.updated events, want the one", n)
	}
}

func TestWhatAWriterOrTheOwnerTouchedInTheOwnerFileStands(t *testing.T) {
	aliases := []string{"Alex Rivera", "Alex", "the owner"}
	for name, touch := range map[string]func(*Store){
		"a writer's own notes": func(s *Store) {
			notes := "- \"call me Alex\" (said 2026-09-02, t1)"
			if _, _, err := s.UpdateStandingDocument(OwnerID, StandingUpdate{Notes: &notes}); err != nil {
				t.Fatal(err)
			}
			_ = s.Append(EventStandingUpdated, EventIDs{StandingID: OwnerID},
				map[string]any{"fields": []string{"notes"}, "by": "system"})
		},
		"a writer's aliases, the seed's words kept": func(s *Store) {
			if _, _, err := s.UpdateStandingDocument(OwnerID, StandingUpdate{Aliases: &aliases}); err != nil {
				t.Fatal(err)
			}
			_ = s.Append(EventStandingUpdated, EventIDs{StandingID: OwnerID},
				map[string]any{"fields": []string{"aliases"}, "by": "system"})
		},
		"a hand edit": func(s *Store) {
			_ = s.Append(EventStandingHandEdited, EventIDs{StandingID: OwnerID},
				map[string]any{"id": OwnerID})
		},
	} {
		dir := seededTheOldWay(t, touch)
		s := reopen(t, dir)
		row, err := s.GetStandingDocument(OwnerID)
		if err != nil || row.Notes == "" {
			t.Errorf("%s: the owner's notes were blanked (%v)", name, err)
		}
		for _, event := range eventsOf(t, s, EventStandingUpdated) {
			if strings.Contains(string(event.Payload), "profile_seed") {
				t.Errorf("%s: the seed cleanup ran", name)
			}
		}
	}
}

func TestTheOwnerDocumentStaysActive(t *testing.T) {
	s := openTestStore(t)
	if _, _, err := s.UpdateOwner(OwnerUpdate{Name: ptr("Alex Rivera")}); err != nil {
		t.Fatal(err)
	}
	completed := StatusCompleted
	row, changed, err := s.UpdateStandingDocument(OwnerID, StandingUpdate{Status: &completed})
	if err != nil || len(changed) != 0 || row.Status != StatusActive {
		t.Errorf("the owner document = %q, changed %v (%v)", row.Status, changed, err)
	}
	if after, _ := s.GetStandingDocument(OwnerID); after.Status != StatusActive {
		t.Errorf("the stored owner document is %q", after.Status)
	}
}

func TestTheOwnerDocumentStaysAPerson(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	s := reopen(t, dir)
	if _, _, err := s.UpdateOwner(OwnerUpdate{Name: ptr("Alex Rivera")}); err != nil {
		t.Fatal(err)
	}
	organization := KindOrganization
	row, changed, err := s.UpdateStandingDocument(OwnerID, StandingUpdate{Kind: &organization})
	if err != nil || len(changed) != 0 || row.Kind != KindPerson {
		t.Errorf("an update made the owner %q, changed %v (%v)", row.Kind, changed, err)
	}
	if err := s.CommitMemory("Owner named"); err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(memoryFile(t, s, OwnerFile), "kind: person\n",
		"kind: organization\n", 1)
	if err := os.WriteFile(filepath.Join(s.DataDir(), MemoryDir, filepath.FromSlash(OwnerFile)),
		[]byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadBackEdits(); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.GetStandingDocument(OwnerID); after.Kind != KindPerson {
		t.Errorf("a hand edit made the owner %q", after.Kind)
	}
	if _, err := s.q.Exec(`UPDATE standing_documents SET kind = ? WHERE id = ?`,
		KindOrganization, OwnerID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if after, _ := reopen(t, dir).GetStandingDocument(OwnerID); after.Kind != KindPerson {
		t.Errorf("the taxonomy fold left the owner %q", after.Kind)
	}
}
