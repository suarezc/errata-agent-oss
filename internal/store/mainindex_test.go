package store

import (
	"fmt"
	"strings"
	"testing"
)

func aPage(t *testing.T, s *Store, title, body string) Artifact {
	t.Helper()
	a, err := s.AddArtifact(ArtifactInput{Kind: KindSource, Title: title, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

const navOnEveryPage = `- Rooms (https://example.com/rooms)
- Dining (https://example.com/dining)
- Offers (https://example.com/offers)
- Rooms and suites (https://example.com/suites)`

func TestAPageIsIndexedByWhatItSaysAndNotByItsFurniture(t *testing.T) {
	s := openTestStore(t)

	careers := aPage(t, s, "Careers", "# Careers\n\n"+navOnEveryPage+`

We are hiring a night auditor and two line cooks, and the application is a form at the bottom of this page with three questions on it.

© 2026 Hotel Vesta`)

	rooms := aPage(t, s, "Stay", "# The two rooms\n\n"+navOnEveryPage+`

Both rooms are corner rooms on the fifth floor. The double sleeps two and has a desk and a kettle, and the twin is the room the tech floor books when two of them travel together.

Doubles from $128 a night`)

	hits := found(t, s, "rooms")
	if len(hits) == 0 {
		t.Fatal("nothing matched")
	}
	if hits[0] != rooms.ID+":"+RecordDocument {
		t.Errorf("the first hit for \"rooms\" is %q, want the page the rooms are on (%s); "+
			"all of them: %v", hits[0], rooms.ID, hits)
	}

	for _, hit := range hits {
		if hit == careers.ID+":"+RecordDocument {
			t.Errorf("the careers page was found by its navigation: %v", hits)
		}
	}
}

func TestARebuildDropsAPagesBodyAltogether(t *testing.T) {
	s := openTestStore(t)
	page := aPage(t, s, "Stay", "# The two rooms\n\n"+navOnEveryPage+`

Both rooms are corner rooms on the fifth floor, and the double has a desk, a kettle and a view over 5th Street.

© 2026 Hotel Vesta`)

	if _, err := s.q.Exec(
		`DELETE FROM record_fts WHERE rowid IN (SELECT seq FROM record_pieces WHERE hit = ?)`,
		page.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec("DELETE FROM record_pieces WHERE hit = ?", page.ID); err != nil {
		t.Fatal(err)
	}
	for _, passage := range strings.Split(page.Body, "\n\n") {
		res, err := s.q.Exec(
			`INSERT INTO record_pieces (title, body, hit, id, kind, task, at, retrieved)
			 VALUES (?, ?, ?, ?, ?, '', ?, '')`,
			page.Title, passage, page.ID, page.ID, RecordDocument, page.CreatedAt,
		)
		if err != nil {
			t.Fatal(err)
		}
		seq, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.q.Exec(
			`INSERT INTO record_fts (rowid, title, body, hit, id, kind, task, at, retrieved)
			 VALUES (?, ?, ?, ?, ?, ?, '', ?, '')`,
			seq, page.Title, passage, page.ID, page.ID, RecordDocument, page.CreatedAt,
		); err != nil {
			t.Fatal(err)
		}
	}
	if len(found(t, s, "kettle")) == 0 {
		t.Fatal("the older index did not hold the body, so this proves nothing")
	}

	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}

	if hits := found(t, s, "offers"); len(hits) != 0 {
		t.Errorf("the rebuilt index still holds the navigation: %v", hits)
	}
	if hits := found(t, s, "kettle"); len(hits) != 0 {
		t.Errorf("the rebuilt index still holds the page's body: %v", hits)
	}
	if hits := found(t, s, "rooms"); len(hits) == 0 {
		t.Error("the rebuild dropped the page's own heading")
	}

	built, _, err := s.Setting(RecordIndexBuilt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(built, RecordIndexVersion+" ") {
		t.Errorf("the marker = %q, want it to name version %s", built, RecordIndexVersion)
	}
}

func TestAnIndexBuiltByOlderRulesIsBuiltAgain(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	page := aPage(t, s, "Stay", "# The two rooms\n\n"+navOnEveryPage+`

Both rooms are corner rooms on the fifth floor, with a desk and a kettle in each.`)

	res, err := s.q.Exec(
		`INSERT INTO record_pieces (title, body, hit, id, kind, task, at, retrieved)
		 VALUES (?, ?, ?, ?, ?, '', ?, '')`,
		page.Title, navOnEveryPage, page.ID, page.ID, RecordDocument, page.CreatedAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(
		`INSERT INTO record_fts (rowid, title, body, hit, id, kind, task, at, retrieved)
		 VALUES (?, ?, ?, ?, ?, ?, '', ?, '')`,
		seq, page.Title, navOnEveryPage, page.ID, page.ID, RecordDocument, page.CreatedAt,
	); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(RecordIndexBuilt, "2026-09-09T00:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	if hits := found(t, reopened, "offers"); len(hits) != 0 {
		t.Errorf("the older index survived the open: %v", hits)
	}
	if hits := found(t, reopened, "kettle"); len(hits) != 0 {
		t.Errorf("the rebuild kept the page's body: %v", hits)
	}
	if hits := found(t, reopened, "rooms"); len(hits) == 0 {
		t.Error("the rebuild dropped the page's own heading")
	}
}

func TestAPageIsRankedByItsOwnHeading(t *testing.T) {
	s := openTestStore(t)
	for i, body := range []string{
		"# Parking\n\nThe garage is on Mission Street and costs forty dollars a night.",
		"# Meetings\n\nThree meeting rooms on the second floor, each with a screen.",
		"# Getting here\n\nThe train from the airport takes half an hour.",
		"# Housekeeping\n\nTurndown is at six unless the card is on the handle.",
		"# The bar\n\nCocktails from four until midnight, with wines by the glass.",
		"# Gym\n\nOpen at all hours, with weights, two treadmills and a rower.",
		"# Laundry\n\nSame-day service if the bag is at the desk before nine.",
		"# Late checkout\n\nUntil two in the afternoon when the house is not full.",
	} {
		aPage(t, s, fmt.Sprintf("Page %d | Hotel Vesta", i), body)
	}

	pool := aPage(t, s, "Amenities | Hotel Vesta", `# The rooftop pool

Towels are at the desk by the stairs, and the loungers along the south wall are first come first served from seven in the morning.`)

	rooms := aPage(t, s, "Stay | Hotel Vesta", `# The two rooms

Every room has pool towels in the wardrobe, beside the robes and the spare pillows, and housekeeping will bring more up on request.`)

	hits := found(t, s, "pool towels")
	if len(hits) != 1 || hits[0] != pool.ID+":"+RecordDocument {
		t.Fatalf("hits = %v, want only the page whose heading says pool (%s); "+
			"the other page only says it in its body, which is not indexed", hits, pool.ID)
	}
	for _, hit := range hits {
		if hit == rooms.ID+":"+RecordDocument {
			t.Errorf("the rooms page was found by its body: %v", hits)
		}
	}

	var heading string
	if err := s.q.QueryRow(
		"SELECT heading FROM record_pieces WHERE hit = ? AND body = ''", pool.ID,
	).Scan(&heading); err != nil {
		t.Fatal(err)
	}
	if heading != "The rooftop pool" {
		t.Errorf("the indexed heading = %q", heading)
	}
}

// This also guards migrateRecordIndex's reshape: record_pieces already held a
// row when record_fts was dropped and recreated, and the fresh fts5 index
// must be rebuilt from it before anything deletes from record_fts, or the
// delete finds the index inconsistent with its content table.
func TestAnIndexWithoutTheHeadingColumnIsWrittenAgain(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	page := aPage(t, s, "Amenities | Hotel Vesta", `# The rooftop pool

Open from seven until ten, heated through the winter, and there are towels at the desk.`)

	for _, statement := range []string{
		"DROP TABLE record_fts",
		`CREATE VIRTUAL TABLE record_fts USING fts5(title, body, hit UNINDEXED,
		   id UNINDEXED, kind UNINDEXED, task UNINDEXED, at UNINDEXED,
		   retrieved UNINDEXED, tokenize = 'unicode61 remove_diacritics 2')`,
	} {
		if _, err := s.q.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSetting(RecordIndexBuilt, "2 2026-09-10T00:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	hits := found(t, reopened, "rooftop pool")
	if len(hits) != 1 || hits[0] != page.ID+":"+RecordDocument {
		t.Fatalf("hits = %v, want the page written again with its heading", hits)
	}
	built, _, err := reopened.Setting(RecordIndexBuilt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(built, RecordIndexVersion+" ") {
		t.Errorf("the marker = %q", built)
	}
}
