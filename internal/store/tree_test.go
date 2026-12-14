package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
}

func memoryFile(t *testing.T, s *Store, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.DataDir(), MemoryDir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return string(raw)
}

func commits(t *testing.T, s *Store) []string {
	t.Helper()
	log, err := git(filepath.Join(s.DataDir(), MemoryDir), "log", "--format=%s")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(log), "\n")
}

func committedIn(t *testing.T, s *Store, rev string) []string {
	t.Helper()
	out, err := git(filepath.Join(s.DataDir(), MemoryDir), "show", "--name-only",
		"--format=", rev)
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(out)
	sort.Strings(names)
	return names
}

func documentFiles(t *testing.T, s *Store) []string {
	t.Helper()
	files, err := s.scanTree()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, file := range files {
		out = append(out, file.path)
	}
	sort.Strings(out)
	return out
}

func insertRow(t *testing.T, s *Store, d StandingDocument) {
	t.Helper()
	insertRowArchived(t, s, d, false)
}

func insertRowArchived(t *testing.T, s *Store, d StandingDocument, flag bool) {
	t.Helper()
	archived := 0
	if flag {
		archived = 1
	}
	if _, err := s.q.Exec(
		`INSERT INTO standing_documents
		   (id, title, brief, notes, version, archived, created_at, updated_at, kind,
		    aliases, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), 'active'))`,
		d.ID, d.Title, d.Brief, d.Notes, d.Version, archived,
		d.CreatedAt, d.UpdatedAt, d.Kind, jsonList(d.Aliases), d.Status); err != nil {
		t.Fatal(err)
	}
}

func eventsOf(t *testing.T, s *Store, kind string) []Event {
	t.Helper()
	events, err := s.EventsOfType(kind, 0)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestEachKindIsFiledWhereTheLayoutSaysAndReadsBackWhole(t *testing.T) {
	s := openTestStore(t)
	if _, _, err := s.UpdateOwner(OwnerUpdate{Name: ptr("Alex Rivera")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.WriteIndex(KindOnePager, "Where the owner is\n- New York"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		OwnerID: OwnerFile,
	}
	for _, in := range []struct {
		input StandingInput
		path  string
	}{
		{StandingInput{Title: "2026-09-22", Kind: KindDay, Notes: "a day"},
			"timeline/daily/2026-09-22.md"},
		{StandingInput{Title: "Week ending 2026-09-20", Kind: KindWeek, Notes: "a week"},
			"timeline/weekly/2026-W38.md"},
		{StandingInput{Title: "Ada Lovelace", Kind: KindPerson, Notes: "a friend"},
			"entities/people/ada-lovelace.md"},
		{StandingInput{Title: "Northgate Commons", Kind: KindOrganization},
			"entities/orgs/northgate-commons.md"},
		{StandingInput{Title: "Errata app", Kind: KindProject}, "entities/projects/errata-app.md"},
		{StandingInput{Title: "SF housing", Kind: KindWorkstream, Brief: "Find a flat.\n\nNear SPC.",
			Notes:   "## Found\n\nTwo listings.",
			Aliases: []string{"the SF search", `say "yes"`}}, "workstreams/sf-housing.md"},
		{StandingInput{Title: "Flanigan's: the menu", Kind: "restaurant menu", Notes: "fries"},
			"workstreams/flanigan-s-the-menu.md"},
		{StandingInput{Title: "Oregon trip", Notes: "## Brief\n\nnot a brief"},
			"workstreams/oregon-trip.md"},
		{StandingInput{Title: "Rent is due on the 1st", Kind: KindFact, Notes: "every month"},
			"knowledge/facts/rent-is-due-on-the-1st.md"},
	} {
		d, err := s.CreateStandingDocument(in.input)
		if err != nil {
			t.Fatal(err)
		}
		want[d.ID] = in.path
	}
	onePager, _ := s.Index(KindOnePager)
	want[onePager.ID] = "one-pager.md"

	old, err := s.CreateStandingDocument(StandingInput{Title: "Old", Notes: "gone",
		Status: StatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	want[old.ID] = "workstreams/old.md"
	if _, err := s.CreateStandingDocument(StandingInput{Title: PreferencesTitle,
		Kind: KindPreferences, Notes: "- m1 (rule, 1): aisle"}); err != nil {
		t.Fatal(err)
	}

	where, err := s.treeIndex()
	if err != nil {
		t.Fatal(err)
	}
	if len(where) != len(want) {
		t.Errorf("filed %v, want %v", where, want)
	}
	for id, path := range want {
		if where[id] != path {
			t.Errorf("%s is at %q, want %q", id, where[id], path)
			continue
		}
		row, err := s.GetStandingDocument(id)
		if err != nil {
			t.Fatal(err)
		}
		back, ok := ParseDocument(memoryFile(t, s, path))
		if !ok || back.ID != id {
			t.Fatalf("%s does not parse: %+v", path, back)
		}
		if fields := contentDiffers(row, back); len(fields) > 0 {
			t.Errorf("%s reads back differently in %v:\n%s", path, fields, memoryFile(t, s, path))
		}
	}
	owner := memoryFile(t, s, OwnerFile)
	for _, line := range []string{"id: owner\n", "kind: person\n", "title: Alex Rivera\n",
		"aliases: [user, Alex Rivera, Alex]\n"} {
		if !strings.Contains(owner, line) {
			t.Errorf("the owner's file lacks %q:\n%s", line, owner)
		}
	}
	row, _ := s.GetStandingDocument(OwnerID)
	if strings.Join(row.Aliases, "|") != "Alex Rivera|Alex" {
		t.Errorf("the owner's row took the file's own alias: %v", row.Aliases)
	}
	housing := memoryFile(t, s, "workstreams/sf-housing.md")
	if !strings.Contains(housing, "\n## Brief\n\nFind a flat.\n\nNear SPC.\n\n## Notes\n\n## Found\n") ||
		strings.Contains(housing, "sources:") ||
		!strings.Contains(housing, "kind: workstream\nstatus: active\n") {
		t.Errorf("the housing file:\n%s", housing)
	}
	menu := memoryFile(t, s, "workstreams/flanigan-s-the-menu.md")
	if !strings.Contains(menu, `title: "Flanigan's: the menu"`) {
		t.Errorf("a title with a colon is not quoted")
	}
	if !strings.Contains(menu, "kind: workstream\ntype: restaurant menu\nstatus: active\n") {
		t.Errorf("a word of its own is not the type of a workstream:\n%s", menu)
	}
	if !strings.Contains(memoryFile(t, s, "workstreams/old.md"), "status: completed\n") {
		t.Errorf("a completed document is not filed as completed")
	}
	if day := memoryFile(t, s, "timeline/daily/2026-09-22.md"); strings.Contains(day, "status:") ||
		!strings.Contains(day, "kind: day\n") {
		t.Errorf("the day file:\n%s", day)
	}
}

func TestTwoRowsWithOneTitleGetTwoFiles(t *testing.T) {
	s := openTestStore(t)
	first, err := s.CreateStandingDocument(StandingInput{Title: "Restaurant search", Notes: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateStandingDocument(StandingInput{Title: "Restaurant Search!", Notes: "second"})
	if err != nil {
		t.Fatal(err)
	}
	plain := "workstreams/restaurant-search.md"
	suffixed := "workstreams/restaurant-search-" + idTail(second.ID) + ".md"
	if got := documentFiles(t, s); strings.Join(got, "|") != suffixed+"|"+plain {
		t.Fatalf("files = %v", got)
	}
	if !strings.Contains(memoryFile(t, s, plain), "id: "+first.ID+"\n") ||
		!strings.Contains(memoryFile(t, s, plain), "\nfirst\n") {
		t.Errorf("the first file was replaced:\n%s", memoryFile(t, s, plain))
	}
	if !strings.Contains(memoryFile(t, s, suffixed), "id: "+second.ID+"\n") {
		t.Errorf("the second file:\n%s", memoryFile(t, s, suffixed))
	}

	notes := "second, again"
	if _, _, err := s.UpdateStandingDocument(second.ID, StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	completed := StatusCompleted
	if _, _, err := s.UpdateStandingDocument(first.ID,
		StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	if got := documentFiles(t, s); strings.Join(got, "|") != suffixed+"|"+plain {
		t.Fatalf("after the first is completed, files = %v", got)
	}
	if !strings.Contains(memoryFile(t, s, plain), "status: completed\n") {
		t.Errorf("the status did not reach the file:\n%s", memoryFile(t, s, plain))
	}
	if !strings.Contains(memoryFile(t, s, suffixed), "\nsecond, again\n") {
		t.Errorf("the update did not reach the file")
	}

	title := "Pizza search"
	if _, _, err := s.UpdateStandingDocument(second.ID, StandingUpdate{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if got := documentFiles(t, s); strings.Join(got, "|") !=
		"workstreams/pizza-search.md|"+plain {
		t.Fatalf("a new title did not move the file: %v", got)
	}
	active := StatusActive
	if _, _, err := s.UpdateStandingDocument(first.ID, StandingUpdate{Status: &active}); err != nil {
		t.Fatal(err)
	}
	if got := documentFiles(t, s); strings.Join(got, "|") !=
		"workstreams/pizza-search.md|"+plain {
		t.Fatalf("a status flip moved a file: %v", got)
	}
}

func TestTheMigrationGivesTheOlderOfTwoTitlesThePlainName(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	insertRow(t, s, StandingDocument{ID: "doc-01M2BBBBBBBBBBBBBBBBBBBBBB", Title: "Golden Gate walk",
		Notes: "newer", Version: 1, CreatedAt: "2026-09-19T10:00:00.000Z",
		UpdatedAt: "2026-09-19T10:00:00.000Z"})
	insertRow(t, s, StandingDocument{ID: "doc-01M2AAAAAAAAAAAAAAAAAAAAAA", Title: "Golden Gate walk",
		Notes: "older", Version: 1, CreatedAt: "2026-09-18T10:00:00.000Z",
		UpdatedAt: "2026-09-18T10:00:00.000Z"})
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.Contains(memoryFile(t, s, "workstreams/golden-gate-walk.md"), "\nolder\n") ||
		!strings.Contains(memoryFile(t, s, "workstreams/golden-gate-walk-bbbbbb.md"),
			"\nnewer\n") {
		t.Errorf("files = %v", documentFiles(t, s))
	}
}

func TestAMigrationKilledPartwayIsFinishedByTheNextOpen(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := []StandingDocument{}
	for i, title := range []string{"Japan trip", "Denver lodging", "NYC apartment",
		"Chicago hotel", "Iceland aurora"} {
		d := StandingDocument{ID: "doc-01M2" + strings.Repeat(string(rune('A'+i)), 22),
			Kind: KindWorkstream, Status: StatusActive,
			Title: title, Notes: title + " notes", Version: 2, Aliases: []string{},
			CreatedAt: "2026-09-1" + string(rune('0'+i)) + "T10:00:00.000Z",
			UpdatedAt: "2026-09-1" + string(rune('0'+i)) + "T11:00:00.000Z"}
		insertRow(t, s, d)
		rows = append(rows, d)
	}
	s.Close()

	root := filepath.Join(dir, MemoryDir)
	for _, d := range rows[:2] {
		dirName, name := documentPlace(d)
		if err := writeAtomic(filepath.Join(root, filepath.FromSlash(placeJoin(dirName, name))),
			RenderDocument(d)); err != nil {
			t.Fatal(err)
		}
	}
	dirName, name := documentPlace(rows[2])
	torn := filepath.Join(root, filepath.FromSlash(placeJoin(dirName, name))) + ".writing"
	if err := os.WriteFile(torn, []byte("---\nid: "+rows[2].ID+"\ntit"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := documentFiles(t, s); len(got) != 5 {
		t.Fatalf("after the second open the files are %v", got)
	}
	if _, err := os.Stat(torn); !os.IsNotExist(err) {
		t.Errorf("the torn write is still there (%v)", err)
	}
	if got := commits(t, s); strings.Join(got, "|") != LinkNamesMessage+"|"+MigrationMessage {
		t.Errorf("commits = %v", got)
	}
	committed := committedIn(t, s, "HEAD")
	want := append(documentFiles(t, s), ReadmeFile)
	sort.Strings(want)
	if strings.Join(committed, "|") != strings.Join(want, "|") {
		t.Errorf("the migration committed %v, want %v", committed, want)
	}
	for _, d := range rows {
		row, err := s.GetStandingDocument(d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.Version != d.Version || row.UpdatedAt != d.UpdatedAt || row.Notes != d.Notes {
			t.Errorf("the migration changed the row %s: %+v", d.ID, row)
		}
	}
	if edits := eventsOf(t, s, EventStandingHandEdited); len(edits) != 0 {
		t.Errorf("a migrated file was read as a hand edit: %v", edits)
	}
	readme := memoryFile(t, s, ReadmeFile)
	for _, d := range rows {
		if !strings.Contains(readme, "`"+d.ID+"` · "+d.Title) {
			t.Errorf("the README does not list %s:\n%s", d.ID, readme)
		}
	}

	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := commits(t, s); len(got) != 2 {
		t.Errorf("a third open committed again: %v", got)
	}
	if migrated := eventsOf(t, s, EventMemoryMigrated); len(migrated) != 1 {
		t.Errorf("migrated events = %d", len(migrated))
	}
}

func TestFilesWrittenAndNeverCommittedAreCommittedAtTheNextOpen(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "x"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := commits(t, s); strings.Join(got, "|") != RecoveryMessage {
		t.Errorf("commits = %v", got)
	}
}

func TestAHandEditIsReadBackAsTheOwnersEdit(t *testing.T) {
	needGit(t)
	s := openTestStore(t)
	d, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "Dec 3 to 17.",
		Aliases: []string{"japan"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Day 2026-09-22"); err != nil {
		t.Fatal(err)
	}
	path := "workstreams/japan-trip.md"
	edited := strings.Replace(memoryFile(t, s, path), "Dec 3 to 17.",
		"Dec 3 to 17. The owner moved the flight to the 4th.", 1)
	edited = strings.Replace(edited, "aliases: [japan-trip, japan]", "aliases: [japan-trip, japan, tokyo]", 1)
	if err := os.WriteFile(filepath.Join(s.DataDir(), MemoryDir, path), []byte(edited),
		0o600); err != nil {
		t.Fatal(err)
	}

	back, err := s.ReadBackEdits()
	if err != nil || len(back) != 1 {
		t.Fatalf("read back %v (%v)", back, err)
	}
	row, _ := s.GetStandingDocument(d.ID)
	if row.Notes != "Dec 3 to 17. The owner moved the flight to the 4th." ||
		row.Version != d.Version+1 || strings.Join(row.Aliases, "|") != "japan-trip|japan|tokyo" {
		t.Errorf("row = %+v", row)
	}
	events := eventsOf(t, s, EventStandingHandEdited)
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), "moved the flight") ||
		!strings.Contains(string(events[0].Payload), `"text":"---\nid: `+d.ID) {
		t.Errorf("events = %v", events)
	}
	if got := commits(t, s); got[0] != "Owner: Japan trip edited by hand" {
		t.Errorf("commits = %v", got)
	}
	if again, _ := s.ReadBackEdits(); len(again) != 0 {
		t.Errorf("the edit was read back twice: %v", again)
	}
	hits, err := s.SearchRecord([]string{"tokyo"})
	if err != nil || len(hits) == 0 {
		t.Errorf("the edited alias is not indexed: %v (%v)", hits, err)
	}
}

func TestAnOwnerCommitCarriesOnlyTheOwnersPaths(t *testing.T) {
	needGit(t)
	s := openTestStore(t)
	day, err := s.CreateStandingDocument(StandingInput{Title: "2026-09-22", Kind: KindDay, Notes: "a"})
	if err != nil {
		t.Fatal(err)
	}
	subject, err := s.CreateStandingDocument(StandingInput{Title: "Lease", Notes: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Seed"); err != nil {
		t.Fatal(err)
	}
	notes := "the pass wrote this"
	if _, _, err := s.UpdateStandingDocument(day.ID, StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	owner := s.Apart()
	said := "the owner wrote this"
	if _, _, err := owner.UpdateStandingDocument(subject.ID, StandingUpdate{Notes: &said}); err != nil {
		t.Fatal(err)
	}
	if err := owner.CommitMemory("Owner: Lease edited"); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Day 2026-09-22"); err != nil {
		t.Fatal(err)
	}
	if got := commits(t, s); strings.Join(got[:2], "|") != "Day 2026-09-22|Owner: Lease edited" {
		t.Fatalf("commits = %v", got)
	}
	if got := committedIn(t, s, "HEAD~1"); strings.Join(got, "|") != "workstreams/lease.md" {
		t.Errorf("the owner's commit carried %v", got)
	}
	if got := committedIn(t, s, "HEAD"); strings.Join(got, "|") != "timeline/daily/2026-09-22.md" {
		t.Errorf("the pass's commit carried %v", got)
	}
}
