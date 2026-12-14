package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const retiredIndex = `<entry task="task-01M33734W3RA4T3ZWV1P92C0ZA">
The chicken-Parmesan answer named a place without support for it.
</entry>`

func withRetiredIndex(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.CreateStandingDocument(StandingInput{Title: "What each task taught",
		Notes: retiredIndex})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec("UPDATE standing_documents SET kind = ? WHERE id = ?",
		RetiredInsightsKind, row.ID); err != nil {
		t.Fatal(err)
	}
	row.Kind = RetiredInsightsKind
	root := filepath.Join(dir, MemoryDir)
	if held := s.StandingPath(row.ID); held != "" {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(held))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "insights.md"), []byte(RenderDocument(row)),
		0o600); err != nil {
		t.Fatal(err)
	}
	if s.treeOn() {
		if err := s.commitPaths("the index as it stood", []string{"insights.md"}); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	return dir, row.ID
}

func TestTheInsightsIndexRetiresOnceAndLeavesItsTextOnTheRecord(t *testing.T) {
	dir, id := withRetiredIndex(t)
	s := reopen(t, dir)
	if _, err := s.GetStandingDocument(id); err == nil {
		t.Fatalf("the insights row %s is still there", id)
	}
	retired := eventsOf(t, s, EventInsightsRetired)
	if len(retired) != 1 {
		t.Fatalf("%s events = %d, want one", EventInsightsRetired, len(retired))
	}
	var payload struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(retired[0].Payload, &payload); err != nil ||
		payload.ID != id || payload.Text != retiredIndex {
		t.Errorf("the retirement event = %s (%v), want the index's final text", retired[0].Payload, err)
	}
	if _, err := os.Stat(filepath.Join(dir, MemoryDir, "insights.md")); !os.IsNotExist(err) {
		t.Errorf("insights.md is still in the tree (%v)", err)
	}
	if s.treeOn() {
		log, err := git(filepath.Join(dir, MemoryDir), "log", "--format=%s", "-1")
		if err != nil || strings.TrimSpace(log) != InsightsRetiredMessage {
			t.Errorf("the last memory commit = %q (%v), want %q", log, err, InsightsRetiredMessage)
		}
	}
	hits, err := s.SearchRecord([]string{"parmesan"})
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range hits {
		if hit.ID == id {
			t.Errorf("the retired index is still a search hit: %+v", hit)
		}
	}
	s.Close()
	again := reopen(t, dir)
	if n := len(eventsOf(t, again, EventInsightsRetired)); n != 1 {
		t.Errorf("a second open wrote %d retirement events, want the one", n)
	}
}

func TestARecordWithNoInsightsIndexRetiresNothing(t *testing.T) {
	s := openTestStore(t)
	if n := len(eventsOf(t, s, EventInsightsRetired)); n != 0 {
		t.Errorf("a record with no index wrote %d retirement events", n)
	}
}
