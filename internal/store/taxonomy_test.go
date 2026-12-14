package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryKindWordOnTheLiveRecordHasItsPlace(t *testing.T) {
	for _, c := range []struct{ word, kind, typ string }{
		{"", KindWorkstream, ""},
		{"day", KindDay, ""},
		{"week", KindWeek, ""},
		{"structural-facts", KindOnePager, ""},
		{"preferences", KindPreferences, ""},
		{"person", KindPerson, ""},
		{"workstream", KindWorkstream, ""},
		{"search", KindWorkstream, "search"},
		{"plan", KindWorkstream, "plan"},
		{"activity", KindWorkstream, "activity"},
		{"activity search", KindWorkstream, "activity search"},
		{"booking", KindWorkstream, "booking"},
		{"forecast", KindWorkstream, "forecast"},
		{"reservation", KindWorkstream, "reservation"},
		{"restaurant", KindWorkstream, "restaurant"},
		{"restaurant menu", KindWorkstream, "restaurant menu"},
		{"rideshare search", KindWorkstream, "rideshare search"},
		{"trip", KindWorkstream, "trip"},
		{"Organization", KindOrganization, ""},
		{"fact", KindFact, ""},
	} {
		kind, typ := NormalKind(c.word)
		if kind != c.kind || typ != c.typ {
			t.Errorf("%q is %q/%q, want %q/%q", c.word, kind, typ, c.kind, c.typ)
		}
	}
}

func subjects(t *testing.T, s *Store, n int, status, day string) []string {
	t.Helper()
	ids := []string{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("doc-%s-%s-%02d", status, strings.ReplaceAll(day, "-", ""), i)
		at := fmt.Sprintf("%sT10:%02d:00.000Z", day, i)
		insertRow(t, s, StandingDocument{ID: id, Title: id, Kind: KindWorkstream,
			Status: status, Aliases: []string{}, CreatedAt: at,
			UpdatedAt: at})
		ids = append(ids, id)
	}
	return ids
}

func windowIDs(t *testing.T, s *Store, n int) []string {
	t.Helper()
	window, err := s.StandingWindow(n)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, d := range window {
		out = append(out, d.ID)
	}
	return out
}

func TestTheWindowNeverClipsAnActiveSubject(t *testing.T) {
	s := openTestStore(t)
	active := subjects(t, s, 15, StatusActive, "2026-09-10")
	subjects(t, s, 4, StatusCompleted, "2026-09-20")
	got := windowIDs(t, s, 10)
	if len(got) != 15 {
		t.Fatalf("the window holds %d, want all 15 active and no completed: %v", len(got), got)
	}
	held := map[string]bool{}
	for _, id := range got {
		held[id] = true
	}
	for _, id := range active {
		if !held[id] {
			t.Errorf("the window clipped the active subject %s", id)
		}
	}
}

func TestTheWindowIsPaddedWithTheMostRecentlyCompleted(t *testing.T) {
	s := openTestStore(t)
	active := subjects(t, s, 2, StatusActive, "2026-09-01")
	completed := subjects(t, s, 4, StatusCompleted, "2026-09-10")
	want := []string{active[1], active[0], completed[3], completed[2], completed[1]}
	if got := windowIDs(t, s, 5); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("window = %v, want %v", got, want)
	}

	done := StatusCompleted
	if _, _, err := s.UpdateStandingDocument(active[0], StandingUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	want = []string{active[1], active[0], completed[3], completed[2], completed[1]}
	if got := windowIDs(t, s, 5); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("after one more is completed, window = %v, want %v", got, want)
	}
	window, _ := s.StandingWindow(5)
	if !window[1].Completed() {
		t.Errorf("the newly completed subject is not padding: %+v", window[1])
	}

	notes := "the next leg"
	if _, _, err := s.UpdateStandingDocument(completed[0], StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	got := windowIDs(t, s, 3)
	if strings.Join(got, "|") != active[1]+"|"+completed[0]+"|"+active[0] {
		t.Errorf("window = %v: the most recently written completed pad it", got)
	}
	for _, id := range got {
		if id == completed[3] {
			t.Errorf("an older completed subject did not age out: %v", got)
		}
	}

	again := StatusActive
	if _, _, err := s.UpdateStandingDocument(completed[3], StandingUpdate{Status: &again}); err != nil {
		t.Fatal(err)
	}
	window, _ = s.StandingWindow(1)
	if len(window) != 2 || window[0].ID != completed[3] || window[0].Completed() {
		t.Errorf("a subject made active again is not on the floor: %+v", window)
	}
}

const legacyFile = "---\nid: %s\ntype: %s\ntitle: %s\naliases: []\nversion: 1\n" +
	"updated: 2026-09-01T10:00:00.000Z\nsources: []\n---\n\n%s\n"

func seedLegacy(t *testing.T, dir string) {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, row := range []struct {
		id, kind, title string
		archived        bool
	}{
		{"doc-01M2AAAAAAAAAAAAAAAAAAAAAA", "search", "Restaurant search", false},
		{"doc-01M2BBBBBBBBBBBBBBBBBBBBBB", "trip", "Oregon trip", true},
		{"doc-01M2CCCCCCCCCCCCCCCCCCCCCC", "person", "Ada Lovelace", false},
		{"doc-01M2DDDDDDDDDDDDDDDDDDDDDD", "", "Lease", false},
		{"doc-01M2EEEEEEEEEEEEEEEEEEEEEE", KindPreferences, PreferencesTitle, true},
	} {
		insertRowArchived(t, s, StandingDocument{ID: row.id, Title: row.title, Kind: row.kind,
			Notes: row.title + " notes", Version: 1, Aliases: []string{},
			CreatedAt: "2026-09-01T10:00:00.000Z", UpdatedAt: "2026-09-01T10:00:00.000Z"},
			row.archived)
	}
	root := filepath.Join(dir, MemoryDir)
	for path, raw := range map[string]string{
		"workstreams/active/restaurant-search.md": fmt.Sprintf(legacyFile,
			"doc-01M2AAAAAAAAAAAAAAAAAAAAAA", "search", "Restaurant search",
			"Restaurant search notes"),
		"entities/people/ada-lovelace.md": fmt.Sprintf(legacyFile,
			"doc-01M2CCCCCCCCCCCCCCCCCCCCCC", "person", "Ada Lovelace", "Ada Lovelace notes"),
	} {
		if err := writeAtomic(filepath.Join(root, filepath.FromSlash(path)), raw); err != nil {
			t.Fatal(err)
		}
	}
}

func checkTaxonomy(t *testing.T, s *Store) {
	t.Helper()
	for _, want := range []struct {
		id, kind, typ, status, path string
	}{
		{"doc-01M2AAAAAAAAAAAAAAAAAAAAAA", KindWorkstream, "search", StatusActive,
			"workstreams/restaurant-search.md"},
		{"doc-01M2BBBBBBBBBBBBBBBBBBBBBB", KindWorkstream, "trip", StatusCompleted,
			"workstreams/oregon-trip.md"},
		{"doc-01M2CCCCCCCCCCCCCCCCCCCCCC", KindPerson, "", StatusActive,
			"entities/people/ada-lovelace.md"},
		{"doc-01M2DDDDDDDDDDDDDDDDDDDDDD", KindWorkstream, "", StatusActive,
			"workstreams/lease.md"},
	} {
		row, err := s.GetStandingDocument(want.id)
		if err != nil {
			t.Fatal(err)
		}
		if row.Kind != want.kind || row.Status != want.status || row.Version != 1 ||
			row.UpdatedAt != "2026-09-01T10:00:00.000Z" {
			t.Errorf("%s = %+v", want.id, row)
		}
		if path := s.StandingPath(want.id); path != want.path {
			t.Errorf("%s is filed at %q, want %q", want.id, path, want.path)
			continue
		}
		back, legacy, ok := parseDocument(memoryFile(t, s, want.path))
		if !ok || legacy || back.Kind != want.kind || back.Type != want.typ ||
			back.Status != want.status {
			t.Errorf("%s reads back as %+v (legacy %v)", want.path, back, legacy)
		}
		if row.Type != want.typ {
			t.Errorf("%s has the type %q, want %q", want.id, row.Type, want.typ)
		}
	}
	legacy, err := s.GetStandingDocument("doc-01M2EEEEEEEEEEEEEEEEEEEEEE")
	if err != nil || legacy.Kind != KindPreferences || !legacy.Completed() {
		t.Errorf("the retired preferences = %+v (%v)", legacy, err)
	}
	if path := s.StandingPath(legacy.ID); path != "" {
		t.Errorf("the retired preferences got a file at %s", path)
	}
	var archived int
	if err := s.q.QueryRow(
		"SELECT count(*) FROM standing_documents WHERE archived <> 0").Scan(&archived); err != nil ||
		archived != 0 {
		t.Errorf("%d rows are still archived (%v)", archived, err)
	}
	if _, err := os.Stat(filepath.Join(s.DataDir(), MemoryDir, "workstreams", "active")); !os.IsNotExist(err) {
		t.Errorf("workstreams/active is still there (%v)", err)
	}
	hits, err := s.SearchRecord([]string{"trip"})
	found := false
	for _, hit := range hits {
		found = found || hit.ID == "doc-01M2BBBBBBBBBBBBBBBBBBBBBB"
	}
	if err != nil || !found {
		t.Errorf("a search for the type does not find the trip: %+v (%v)", hits, err)
	}
}

func TestTheTaxonomyIsMechanicalAndRunsOnce(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	seedLegacy(t, dir)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkTaxonomy(t, s)
	normalized := eventsOf(t, s, EventStandingNormalized)
	if len(normalized) != 4 {
		t.Errorf("normalized events = %d, want the four rows whose kind or status moved",
			len(normalized))
	}
	for _, event := range normalized {
		if strings.Contains(string(event.Payload), `"id":"doc-01M2BBBBBBBBBBBBBBBBBBBBBB"`) &&
			(!strings.Contains(string(event.Payload), `"was":"trip"`) ||
				!strings.Contains(string(event.Payload), `"archived":true`)) {
			t.Errorf("the archived trip's event = %s", event.Payload)
		}
	}
	history := commits(t, s)
	if len(history) < 2 || history[0] != LinkNamesMessage || history[1] != TaxonomyMessage {
		t.Errorf("commits = %v", history)
	}
	if !strings.Contains(memoryFile(t, s, ReadmeFile), "workstreams/oregon-trip.md") {
		t.Error("the README does not list the file the archived row gained")
	}
	s.Close()

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkTaxonomy(t, s)
	if again := eventsOf(t, s, EventStandingNormalized); len(again) != len(normalized) {
		t.Errorf("a second open normalized again: %d events", len(again))
	}
	if moved := eventsOf(t, s, EventMemoryTaxonomy); len(moved) != 1 {
		t.Errorf("taxonomy events = %d, want the first open alone", len(moved))
	}
	if again := commits(t, s); strings.Join(again, "|") != strings.Join(history, "|") {
		t.Errorf("a second open committed: %v after %v", again, history)
	}
	if edits := eventsOf(t, s, EventStandingHandEdited); len(edits) != 0 {
		t.Errorf("a file the taxonomy wrote was read as a hand edit: %v", edits)
	}
}

func TestTheTaxonomyRunsWithNoGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	seedLegacy(t, dir)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkTaxonomy(t, s)
	if _, err := os.Stat(filepath.Join(dir, MemoryDir, ".git")); !os.IsNotExist(err) {
		t.Errorf("a repository appeared with no git to make one (%v)", err)
	}
}

func TestAHandEditOfTheStatusIsReadBack(t *testing.T) {
	s := openTestStore(t)
	d, err := s.CreateStandingDocument(StandingInput{Title: "Oregon trip", Type: "trip",
		Notes: "Oct 3 to 5."})
	if err != nil {
		t.Fatal(err)
	}
	path := s.StandingPath(d.ID)
	edited := strings.Replace(memoryFile(t, s, path), "status: active", "status: completed", 1)
	edited = strings.Replace(edited, "type: trip", "type: road trip", 1)
	if err := os.WriteFile(filepath.Join(s.DataDir(), MemoryDir, path), []byte(edited),
		0o600); err != nil {
		t.Fatal(err)
	}
	if back, err := s.ReadBackEdits(); err != nil || len(back) != 1 {
		t.Fatalf("read back %v (%v)", back, err)
	}
	row, _ := s.GetStandingDocument(d.ID)
	if !row.Completed() || row.Type != "road trip" || s.StandingPath(d.ID) != path {
		t.Errorf("row = %+v at %s", row, s.StandingPath(d.ID))
	}
}
