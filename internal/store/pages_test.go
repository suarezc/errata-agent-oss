package store

import (
	"fmt"
	"strings"
	"testing"
)

// A store built before pages and page_fts existed, or with their older
// one-row-per-page shape, finds every saved page again once reopened, and
// its record index no longer holds the pages' body text.
func TestAStoreBuiltBeforePageFTSFindsEveryPageAgain(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask("read three pages", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"ptarmigan", "wombat", "kayak"}
	ids := make([]string, len(words))
	for i, word := range words {
		a, err := s.AddArtifact(ArtifactInput{
			TaskID: task.ID, Kind: KindSource, Title: "Page about " + word,
			Body: "a page about " + word + " and the marmalade shop",
			Meta: map[string]any{"url": "https://example.com/" + word},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = a.ID
		// An older index held a saved page's body passages.
		if err := s.write([]indexed{{Hit: a.ID, ID: a.ID, Kind: RecordDocument,
			TaskID: task.ID, Passages: []string{a.Body}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.q.Exec(`DROP TABLE page_fts; DROP TABLE pages;
		CREATE TABLE pages (seq INTEGER PRIMARY KEY, page_id TEXT NOT NULL,
		  task_id TEXT NOT NULL DEFAULT '', step_id TEXT NOT NULL DEFAULT '',
		  title TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
		  retrieved TEXT NOT NULL DEFAULT '', text TEXT NOT NULL DEFAULT '');
		CREATE UNIQUE INDEX pages_id ON pages(page_id);
		CREATE VIRTUAL TABLE page_fts USING fts5(title, text, page_id UNINDEXED,
		  task_id UNINDEXED, step_id UNINDEXED, url UNINDEXED, retrieved UNINDEXED,
		  content = 'pages', content_rowid = 'seq');`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(PageIndexBuilt, "1 2026-09-28T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.SearchRecord([]string{"marmalade"}); err != nil || len(hits) == 0 {
		t.Fatalf("the old record index should find the body word: %v %+v", err, hits)
	}
	s.Close()

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for i, word := range words {
		hits, err := reopened.SearchPages([]string{word}, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) != 1 || hits[0].ID != ids[i] || hits[0].URL != "https://example.com/"+word {
			t.Errorf("the reopened store did not find the page about %s: %+v", word, hits)
		}
	}
	if hits, err := reopened.SearchRecord([]string{"marmalade"}); err != nil || len(hits) != 0 {
		t.Errorf("search_record still finds a saved page by its body: %v %+v", err, hits)
	}
	if hits, err := reopened.SearchRecord([]string{"wombat"}); err != nil || len(hits) != 1 {
		t.Errorf("search_record does not find a saved page by its title: %v %+v", err, hits)
	}

	again, err := reopened.BackfillPages()
	if err != nil {
		t.Fatal(err)
	}
	if again.Pages != len(words) || again.Pieces != len(words) {
		t.Errorf("a rerun wrote %+v, want %d pages in %d pieces", again, len(words), len(words))
	}
	var rows int
	if err := reopened.q.QueryRow("SELECT count(*) FROM pages").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != len(words) {
		t.Errorf("pages holds %d rows after a rerun, want %d", rows, len(words))
	}
}

func sentence(n int) string {
	return fmt.Sprintf("Sentence number %d talks about the harbour ferry timetable.", n)
}

func paragraph(from, count int) string {
	out := []string{}
	for i := 0; i < count; i++ {
		out = append(out, sentence(from+i))
	}
	return strings.Join(out, " ")
}

func checkPieces(t *testing.T, text string, pieces []string) {
	t.Helper()
	for i, piece := range pieces {
		if runes(piece) > pieceMost {
			t.Errorf("piece %d holds %d characters, more than %d", i, runes(piece), pieceMost)
		}
		if !strings.HasSuffix(piece, ".") {
			t.Errorf("piece %d is cut inside a sentence: ...%q", i, piece[max(len(piece)-40, 0):])
		}
	}
	if got, want := strings.Join(strings.Fields(strings.Join(pieces, " ")), " "),
		strings.Join(strings.Fields(text), " "); got != want {
		t.Errorf("the pieces do not hold the page's text in order")
	}
}

func TestAPageWithNoHeadingsSplitsOnParagraphs(t *testing.T) {
	var paragraphs []string
	for i := 0; i < 12; i++ {
		paragraphs = append(paragraphs, paragraph(i*10, 10))
	}
	text := strings.Join(paragraphs, "\n\n")
	pieces := pagePieces(text)
	if len(pieces) < 3 {
		t.Fatalf("a %d-character page came back in %d pieces", runes(text), len(pieces))
	}
	checkPieces(t, text, pieces)
	for i, piece := range pieces {
		for _, one := range strings.Split(piece, "\n\n") {
			found := false
			for _, p := range paragraphs {
				found = found || p == one
			}
			if !found {
				t.Errorf("piece %d splits a paragraph: %q", i, one[:min(len(one), 60)])
			}
		}
	}
}

func TestAPageWithHeadingsStartsAPieceAtAHeading(t *testing.T) {
	var sections []string
	for i := 0; i < 6; i++ {
		sections = append(sections, fmt.Sprintf("## Section %d\n\n%s", i, paragraph(i*20, 20)))
	}
	text := "# The guide\n\n" + strings.Join(sections, "\n\n")
	pieces := pagePieces(text)
	checkPieces(t, text, pieces)
	for i, piece := range pieces[1:] {
		if !strings.HasPrefix(piece, "## Section ") {
			t.Errorf("piece %d does not start at a heading: %q", i+1, piece[:min(len(piece), 40)])
		}
	}
}

func TestALongParagraphSplitsAtSentenceEnds(t *testing.T) {
	text := paragraph(0, 100)
	pieces := pagePieces(text)
	if len(pieces) < 2 {
		t.Fatalf("a %d-character paragraph came back in one piece", runes(text))
	}
	checkPieces(t, text, pieces)
}

// A word of three letters or fewer matches only whole, so "spa" does not find
// "spacious"; a longer word matches as a prefix too, and a whole match ranks
// above a prefix match.
func TestPageSearchMatchesShortWordsWhole(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add := func(title, body string) string {
		a, err := s.AddArtifact(ArtifactInput{Kind: KindSource, Title: title, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	add("Rooms", "Spacious rooms with sparkling views and space to work.")
	spa := add("Wellness", "The spa opens at nine and the sauna at ten.")
	pools := add("Outdoors", "Two heated pools sit beside the garden terrace.")
	pool := add("Indoors", "One heated pool sits beside the garden terrace.")

	hits, err := s.SearchPages([]string{"spa"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != spa {
		t.Errorf("spa found %+v, want only the wellness page", hits)
	}
	hits, err = s.SearchPages([]string{"pool"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != pool || hits[1].ID != pools {
		t.Errorf("pool found %+v, want the whole match first and then the prefix match", hits)
	}
}
