package store

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// pagesSQL holds pages, one row per piece of a saved page's text, and
// page_fts, the word index over those rows. BackfillPages drops and remakes
// both, so an older shape of either is replaced whole.
const pagesSQL = `
CREATE TABLE IF NOT EXISTS pages (
  seq INTEGER PRIMARY KEY,
  page_id TEXT NOT NULL,
  piece INTEGER NOT NULL DEFAULT 0,
  task_id TEXT NOT NULL DEFAULT '',
  step_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  retrieved TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS pages_page ON pages(page_id);
CREATE VIRTUAL TABLE IF NOT EXISTS page_fts USING fts5(
  title,
  text,
  page_id UNINDEXED,
  task_id UNINDEXED,
  step_id UNINDEXED,
  url UNINDEXED,
  retrieved UNINDEXED,
  content = 'pages',
  content_rowid = 'seq',
  tokenize = 'unicode61 remove_diacritics 2'
);
`

// writePage keeps a saved page's rows in pages and page_fts in step with the
// artifacts table. A saved page's text is not in record_fts; search_transcripts
// searches it here.
func (s *Store) writePage(a Artifact) error {
	if a.Kind != KindSource {
		return nil
	}
	return s.Tx(func(tx *Store) error {
		if err := tx.dropPage(a.ID); err != nil {
			return err
		}
		_, err := tx.insertPage(a)
		return err
	})
}

// insertPage writes one pages row per piece of the page's text, and the
// page_fts row for each at the same rowid. It returns how many pieces it wrote.
func (s *Store) insertPage(a Artifact) (int, error) {
	pieces := pagePieces(a.Body)
	url, retrieved := PageURL(a.Meta), RetrievedFromMeta(a.Meta)
	for n, text := range pieces {
		seq, err := s.inserted(
			`INSERT INTO pages (page_id, piece, task_id, step_id, title, url, retrieved, text)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, n, taskOf(a), stepOf(a), a.Title, url, retrieved, text)
		if err != nil {
			return 0, err
		}
		if _, err := s.q.Exec(
			`INSERT INTO page_fts (rowid, title, text, page_id, task_id, step_id, url, retrieved)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			seq, a.Title, text, a.ID, taskOf(a), stepOf(a), url, retrieved); err != nil {
			return 0, err
		}
	}
	return len(pieces), nil
}

func (s *Store) dropPage(pageID string) error {
	if _, err := s.q.Exec(
		`DELETE FROM page_fts WHERE rowid IN (SELECT seq FROM pages WHERE page_id = ?)`,
		pageID); err != nil {
		return err
	}
	_, err := s.q.Exec(`DELETE FROM pages WHERE page_id = ?`, pageID)
	return err
}

func taskOf(a Artifact) string {
	if a.TaskID != nil {
		return *a.TaskID
	}
	return ""
}

func stepOf(a Artifact) string {
	if a.StepID != nil {
		return *a.StepID
	}
	return ""
}

const (
	pieceMost  = 2000
	pieceLeast = 1000
)

var blankLines = regexp.MustCompile(`\n[ \t]*\n`)

// pagePieces splits a page's text into pieces of at most pieceMost
// characters. On a page with heading lines (#), a heading starts a new piece
// once the piece before it holds pieceLeast; a page with none is packed by
// paragraph. A part longer than pieceMost is split at its paragraphs, then
// its lines, then its sentence ends, and only then between words.
func pagePieces(text string) []string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return nil
	}
	units, headed := sections(paragraphs(text))
	var out []string
	current := ""
	for _, unit := range units {
		if runes(unit) > pieceMost {
			if current != "" {
				out, current = append(out, current), ""
			}
			out = append(out, fit(unit, 0)...)
			continue
		}
		if current != "" && (runes(current)+2+runes(unit) > pieceMost ||
			headed && runes(current) >= pieceLeast) {
			out, current = append(out, current), ""
		}
		if current == "" {
			current = unit
		} else {
			current += "\n\n" + unit
		}
	}
	if current != "" {
		out = append(out, current)
	}
	return out
}

func paragraphs(text string) []string {
	var out []string
	for _, block := range blankLines.Split(text, -1) {
		if block = strings.TrimSpace(block); block != "" {
			out = append(out, block)
		}
	}
	return out
}

// sections joins each heading paragraph to the paragraphs after it, up to the
// next heading. With no heading it answers the paragraphs as they are.
func sections(blocks []string) ([]string, bool) {
	var out []string
	headed := false
	for _, block := range blocks {
		if isHeading(block) {
			headed = true
			out = append(out, block)
			continue
		}
		if headed {
			out[len(out)-1] += "\n\n" + block
		} else {
			out = append(out, block)
		}
	}
	return out, headed
}

func isHeading(block string) bool {
	line, _, _ := strings.Cut(block, "\n")
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "#") && strings.HasPrefix(strings.TrimLeft(line, "#"), " ")
}

type splitter struct {
	split func(string) []string
	join  string
}

var splitters = []splitter{
	{paragraphs, "\n\n"},
	{lines, "\n"},
	{sentences, " "},
	{strings.Fields, " "},
}

// fit splits text longer than pieceMost with the splitter at level and packs
// the parts back into pieces of at most pieceMost; a part still too long goes
// to the next splitter. A single word longer than pieceMost is cut.
func fit(text string, level int) []string {
	if runes(text) <= pieceMost {
		return []string{text}
	}
	if level == len(splitters) {
		var out []string
		for r := []rune(text); len(r) > 0; {
			n := min(len(r), pieceMost)
			out, r = append(out, string(r[:n])), r[n:]
		}
		return out
	}
	by := splitters[level]
	parts := by.split(text)
	if len(parts) < 2 {
		return fit(text, level+1)
	}
	var out []string
	current := ""
	for _, part := range parts {
		for _, small := range fit(part, level+1) {
			if current != "" && runes(current)+len(by.join)+runes(small) > pieceMost {
				out, current = append(out, current), ""
			}
			if current == "" {
				current = small
			} else {
				current += by.join + small
			}
		}
	}
	if current != "" {
		out = append(out, current)
	}
	return out
}

func lines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// sentences splits after a full stop, a question mark or an exclamation mark
// that whitespace follows.
func sentences(text string) []string {
	var out []string
	start := 0
	for i := 0; i+1 < len(text); i++ {
		if strings.IndexByte(".?!", text[i]) >= 0 && strings.IndexByte(" \t\n", text[i+1]) >= 0 {
			if one := strings.TrimSpace(text[start : i+1]); one != "" {
				out = append(out, one)
			}
			start = i + 1
		}
	}
	if one := strings.TrimSpace(text[start:]); one != "" {
		out = append(out, one)
	}
	return out
}

func runes(text string) int { return utf8.RuneCountInString(text) }

type PageHit struct {
	ID     string
	Title  string
	URL    string
	Read   string
	TaskID string
	StepID string
	Text   string
	score  float64
}

const PageCandidates = 200

// pageMatch matches a word of three letters or fewer only whole, so "spa"
// does not match "space". A longer word matches whole or as the start of a
// longer word; a whole match scores both terms, so it ranks above.
func pageMatch(words []string) string {
	terms := []string{}
	for _, word := range WithoutStopWords(words) {
		word = strings.TrimSpace(strings.ToLower(word))
		if word == "" || !hasLetterOrDigit(word) {
			continue
		}
		quoted := `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
		if runes(word) <= 3 {
			terms = append(terms, quoted)
		} else {
			terms = append(terms, quoted, quoted+"*")
		}
	}
	return strings.Join(terms, " OR ")
}

// SearchPages ranks saved pages by their best matching piece and answers one
// hit per page, with that piece's text. task_id and step_id keep only the
// pages that task or step saved.
func (s *Store) SearchPages(words []string, taskID, stepID string, limit int) ([]PageHit, error) {
	match := pageMatch(words)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 || limit > PageCandidates {
		limit = PageCandidates
	}
	query := `WITH matched AS MATERIALIZED (
	            SELECT rowid AS seq, bm25(page_fts) AS rank FROM page_fts WHERE page_fts MATCH ?)
	          SELECT p.page_id, p.title, p.url, p.retrieved, p.task_id, p.step_id, p.text,
	                 min(m.rank) AS best
	          FROM matched m JOIN pages p ON p.seq = m.seq`
	args := []any{match}
	where := []string{}
	if taskID = strings.TrimSpace(taskID); taskID != "" {
		where = append(where, "p.task_id = ?")
		args = append(args, taskID)
	}
	if stepID = strings.TrimSpace(stepID); stepID != "" {
		where = append(where, "p.step_id = ?")
		args = append(args, stepID)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " GROUP BY p.page_id ORDER BY best, min(p.seq) LIMIT ?"
	rows, err := s.q.Query(query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PageHit{}
	for rows.Next() {
		var hit PageHit
		if err := rows.Scan(&hit.ID, &hit.Title, &hit.URL, &hit.Read, &hit.TaskID,
			&hit.StepID, &hit.Text, &hit.score); err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}

const PageIndexBuilt = "page_index_built"

const PageIndexVersion = "2"

type PagesIndexed struct {
	Pages  int `json:"pages"`
	Pieces int `json:"pieces"`
}

// BackfillPages drops pages and page_fts, writes every saved page into them
// again, and writes each saved page's record_fts rows again, which removes any
// body passages an older index holds.
func (s *Store) BackfillPages() (PagesIndexed, error) {
	var done PagesIndexed
	err := s.Tx(func(tx *Store) error {
		if _, err := tx.q.Exec(
			`DROP TABLE IF EXISTS page_fts; DROP TABLE IF EXISTS pages;` + pagesSQL); err != nil {
			return err
		}
		artifacts, err := collectArtifacts(tx.q.Query(
			"SELECT "+artifactColumns+" FROM artifacts WHERE kind = ?", string(KindSource)))
		if err != nil {
			return err
		}
		for _, a := range artifacts {
			pieces, err := tx.insertPage(a)
			if err != nil {
				return err
			}
			if pieces > 0 {
				done.Pages++
				done.Pieces += pieces
			}
			if err := tx.dropPieces(a.ID); err != nil {
				return err
			}
			if err := tx.write(artifactPassages(a)); err != nil {
				return err
			}
		}
		return tx.SetSetting(PageIndexBuilt, PageIndexVersion+" "+now())
	})
	return done, err
}

func (s *Store) backfillPages() error {
	done, _, err := s.Setting(PageIndexBuilt)
	if err != nil {
		return err
	}
	if version, _, found := strings.Cut(strings.TrimSpace(done), " "); found &&
		version == PageIndexVersion {
		return nil
	}
	_, err = s.BackfillPages()
	return err
}
