package store

import (
	"context"
	"sort"
	"strings"
)

const (
	ScopeWork = "work"

	ScopeConversation = "conversation"

	// ScopeReference is the reference pages. A search with no scope leaves them out.
	ScopeReference = "reference"
)

var scopeKinds = map[string][]string{
	ScopeWork:         {RecordStep, RecordDocument, RecordRollup, RecordFact},
	ScopeConversation: {RecordFromOwner, RecordFromAgent, RecordQuestion, RecordAnswer},
	ScopeReference:    {RecordReference},
}

// ScopeOf names the side of a hit kind: work or conversation. A subject has neither.
func ScopeOf(kind string) string {
	for scope, kinds := range scopeKinds {
		for _, one := range kinds {
			if one == kind {
				return scope
			}
		}
	}
	return ""
}

// IsSubject reports whether a hit kind is a memory file: a standing document
// that is not a rollup, the owner's document, or a preference file.
func IsSubject(kind string) bool { return kind == RecordStanding }

func hitKinds(scope string) []string {
	if kinds, known := scopeKinds[scope]; known {
		return kinds
	}
	return append(append([]string{}, scopeKinds[ScopeWork]...), scopeKinds[ScopeConversation]...)
}

const (
	SubjectsShown = 3

	// fusionK is the k of reciprocal rank fusion: a hit scores 1/(k+rank) per ranking.
	fusionK = 60

	fusionDepth = 100

	// RollupWeight scales a rollup's fused score, so the original row it
	// summarises ranks first when both match about equally.
	RollupWeight = 0.9

	// RecencyWeight scales the newest-first list. It adds at most 1/64 of 1/61,
	// less than the gap between first and second place on one list, so recency
	// only reorders hits that match about as well.
	RecencyWeight = 1.0 / 64
)

const (
	OrderOldest = "oldest"
	OrderNewest = "newest"
)

// Terms are a query's words for the word ranking: lowercase letters, digits,
// % and ., two characters or longer.
func Terms(query string) []string {
	out := []string{}
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !('a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '%' || r == '.')
	}) {
		if len(word) > 1 {
			out = append(out, word)
		}
	}
	return out
}

type SearchQuery struct {
	Text  string
	Words []string
	Scope string
	Task  string
	Since string
	Until string

	// Subjects is how many subjects to answer; zero answers SubjectsShown.
	Subjects int

	// Recency weighs the hits newest first into the fusion; zero ranks by match alone.
	Recency float64
}

type SearchAnswer struct {
	Subjects []RecordHit
	Hits     []RecordHit
	Pending  int
}

// Search fuses the word ranking and the vector ranking. With no semantic index,
// or when the embedder fails, it ranks by words alone.
func (s *Store) Search(ctx context.Context, q SearchQuery) (SearchAnswer, error) {
	kinds := hitKinds(q.Scope)
	where, args := hitFilter(q)
	byWords, err := s.documents(q.Words, where, args)
	if err != nil {
		return SearchAnswer{}, err
	}
	subjectWords, err := s.documents(q.Words, " AND kind = ?", []any{RecordStanding})
	if err != nil {
		return SearchAnswer{}, err
	}
	keep := map[string]bool{}
	for _, kind := range kinds {
		keep[kind] = true
	}
	byMeaning, subjectMeaning := []Located{}, []Located{}
	var located LocateAnswer
	if s.HasVectors() && strings.TrimSpace(q.Text) != "" {
		located, err = s.Locate(ctx, LocateQuery{About: q.Text})
		if err != nil {
			located = LocateAnswer{}
		}
	}
	for _, row := range located.Rows {
		switch {
		case IsSubject(row.Kind):
			if len(subjectMeaning) < fusionDepth {
				subjectMeaning = append(subjectMeaning, row)
			}
		case keep[row.Kind] && (q.Task == "" || row.TaskID == q.Task) &&
			(q.Since == "" || row.At >= q.Since) && (q.Until == "" || row.At <= q.Until):
			if len(byMeaning) < fusionDepth {
				byMeaning = append(byMeaning, row)
			}
		}
	}
	hits, err := s.fuse(byWords, byMeaning, q.Recency)
	if err != nil {
		return SearchAnswer{}, err
	}
	subjects, err := s.fuse(subjectWords, subjectMeaning, 0)
	if err != nil {
		return SearchAnswer{}, err
	}
	shown := SubjectsShown
	if q.Subjects > 0 {
		shown = q.Subjects
	}
	if len(subjects) > shown {
		subjects = subjects[:shown]
	}
	return SearchAnswer{Subjects: subjects, Hits: hits, Pending: located.Pending}, nil
}

func rrf(rank int) float64 {
	if rank <= 0 {
		return 0
	}
	return 1 / float64(fusionK+rank)
}

// hitFilter is the SQL condition and its arguments for q's scope, task and time window.
func hitFilter(q SearchQuery) (string, []any) {
	kinds := hitKinds(q.Scope)
	where, args := " AND kind IN ("+placeholders(len(kinds))+")", []any{}
	for _, kind := range kinds {
		args = append(args, kind)
	}
	if q.Task != "" {
		where += " AND task = ?"
		args = append(args, q.Task)
	}
	if q.Since != "" {
		where += " AND at >= ?"
		args = append(args, q.Since)
	}
	if q.Until != "" {
		where += " AND at <= ?"
		args = append(args, q.Until)
	}
	return where, args
}

// fuse ranks each hit by reciprocal rank fusion of the full word ranking, the
// full vector ranking and, scaled by recency, every candidate newest first.
func (s *Store) fuse(byWords []RecordHit, byMeaning []Located, recency float64) ([]RecordHit, error) {
	type candidate struct {
		hit                  RecordHit
		at                   string
		words, meaning, time int
	}
	found, order := map[string]*candidate{}, []string{}
	for i, hit := range byWords {
		found[hit.hit] = &candidate{hit: hit, at: hit.At, words: i + 1}
		order = append(order, hit.hit)
	}
	missing := map[string]int{}
	for i, row := range byMeaning {
		one, held := found[row.Hit]
		if !held {
			one = &candidate{at: row.At}
			found[row.Hit] = one
			order = append(order, row.Hit)
			missing[row.Hit] = row.N
		}
		one.meaning = i + 1
	}
	if recency > 0 {
		byTime := append([]string{}, order...)
		sort.SliceStable(byTime, func(i, j int) bool {
			a, b := found[byTime[i]], found[byTime[j]]
			if a.at != b.at {
				return a.at > b.at
			}
			return byTime[i] < byTime[j]
		})
		for i, key := range byTime {
			found[key].time = i + 1
		}
	}
	fetched, err := s.hitsAt(missing)
	if err != nil {
		return nil, err
	}
	out := make([]RecordHit, 0, len(order))
	for _, key := range order {
		one := found[key]
		if one.words == 0 {
			hit, held := fetched[key]
			if !held {
				continue
			}
			one.hit = hit
		}
		hit := one.hit
		hit.fused = rrf(one.words) + rrf(one.meaning) + recency*rrf(one.time)
		if hit.Kind == RecordRollup {
			hit.fused *= RollupWeight
		}
		out = append(out, hit)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.fused != b.fused {
			return a.fused > b.fused
		}
		if a.At != b.At {
			return a.At > b.At
		}
		return a.hit < b.hit
	})
	return collapse(out), nil
}

// collapse keeps the first of the hits whose title and passage read the same.
func collapse(hits []RecordHit) []RecordHit {
	seen, out := map[string]bool{}, make([]RecordHit, 0, len(hits))
	for _, hit := range hits {
		key := plain(hit.Title) + "\x00" + plain(hit.Body)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, hit)
	}
	return out
}

func plain(text string) string { return strings.Join(strings.Fields(strings.ToLower(text)), " ") }

// hitsAt reads each hit with its nth passage, counted from one as the vector index counts.
func (s *Store) hitsAt(want map[string]int) (map[string]RecordHit, error) {
	out := map[string]RecordHit{}
	if len(want) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(want))
	for key := range want {
		args = append(args, key)
	}
	rows, err := s.q.Query(
		`SELECT hit, id, kind, task, at, retrieved, title, body FROM record_pieces
		 WHERE hit IN (`+placeholders(len(args))+`) ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counted := map[string]int{}
	for rows.Next() {
		var hit RecordHit
		var title, body string
		if err := rows.Scan(&hit.hit, &hit.ID, &hit.Kind, &hit.TaskID, &hit.At, &hit.Retrieved,
			&title, &body); err != nil {
			return nil, err
		}
		held := out[hit.hit]
		if held.hit == "" {
			held = hit
		}
		if body == "" {
			held.Title = title
		} else {
			counted[hit.hit]++
			if counted[hit.hit] == want[hit.hit] {
				held.Body = body
			}
		}
		out[hit.hit] = held
	}
	return out, rows.Err()
}

// Timeline lists up to limit of q's filtered hits from offset by the time they
// were written, and counts them all. With words, it lists the hits that hold
// one, each with the first passage that does.
func (s *Store) Timeline(q SearchQuery, newest bool, offset, limit int) ([]RecordHit, int, error) {
	where, args := hitFilter(q)
	direction := "ASC"
	if newest {
		direction = "DESC"
	}
	matched := `SELECT hit, CAST(NULL AS INTEGER) AS passage FROM record_pieces WHERE body = ''` + where
	if len(q.Words) > 0 {
		match := matchExpression(WithoutStopWords(q.Words))
		if match == "" {
			return nil, 0, nil
		}
		matched = `SELECT hit, min(CASE WHEN body <> '' THEN rowid END) AS passage
		           FROM record_fts WHERE record_fts MATCH ?` + where + ` GROUP BY hit`
		args = append([]any{match}, args...)
	}
	var total int
	if err := s.q.QueryRow(`SELECT count(*) FROM (`+matched+`) AS matched`, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.q.Query(
		`WITH matched AS MATERIALIZED (`+matched+`)
		 SELECT p.hit, p.id, p.kind, p.task, p.at, p.retrieved, coalesce(b.body, '')
		 FROM matched m JOIN record_pieces p ON p.hit = m.hit AND p.body = ''
		 LEFT JOIN record_pieces b ON b.seq = m.passage
		 ORDER BY p.at `+direction+`, p.hit `+direction+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, keys := []RecordHit{}, []string{}
	for rows.Next() {
		var hit RecordHit
		if err := rows.Scan(&hit.hit, &hit.ID, &hit.Kind, &hit.TaskID, &hit.At, &hit.Retrieved,
			&hit.Body); err != nil {
			return nil, 0, err
		}
		out = append(out, hit)
		keys = append(keys, hit.hit)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if err := s.fillHeads(out, keys); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}
