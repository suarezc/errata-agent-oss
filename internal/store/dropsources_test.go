package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheFirstOpenDropsTheSourcesLineFromEveryDocumentFileOnce(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	trip, err := s.CreateStandingDocument(StandingInput{
		Title: "New York, October", Notes: "Lucia is booked (seen a12).",
	})
	if err != nil {
		t.Fatal(err)
	}
	where := filepath.Join(dir, MemoryDir, filepath.FromSlash(s.StandingPath(trip.ID)))
	raw, err := os.ReadFile(where)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sources:") {
		t.Fatalf("a new file carries a sources line:\n%s", raw)
	}
	legacy := strings.Replace(string(raw), "\n---\n", "\nsources: [a12, a4]\n---\n", 1)
	if err := os.WriteFile(where, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = reopen(t, dir)
	after, err := os.ReadFile(where)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(raw) {
		t.Errorf("the file after the first open:\n%s\nwant:\n%s", after, raw)
	}
	if n := len(eventsOf(t, s, EventSourcesDropped)); n != 1 {
		t.Errorf("%s events = %d, want one", EventSourcesDropped, n)
	}
	if _, err := exec.LookPath("git"); err == nil && s.treeOn() {
		log, err := git(filepath.Join(dir, MemoryDir), "log", "--format=%s", "-1")
		if err != nil || strings.TrimSpace(log) != SourcesDroppedMessage {
			t.Errorf("the last memory commit = %q (%v)", log, err)
		}
	}
	got, err := s.GetStandingDocument(trip.ID)
	if err != nil || got.Notes != "Lucia is booked (seen a12)." {
		t.Errorf("the document reads %+v (%v)", got, err)
	}
	s.Close()

	again := reopen(t, dir)
	if n := len(eventsOf(t, again, EventSourcesDropped)); n != 1 {
		t.Errorf("a second open wrote %d events, want the one", n)
	}
}
