package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type searchCase struct {
	Name   string `json:"name"`
	Family string `json:"family"`

	Ask    string   `json:"ask"`
	Query  string   `json:"query"`
	K      int      `json:"k"`
	Expect []string `json:"expect"`

	ExpectMiss bool `json:"expect_miss"`

	ExpectNone bool `json:"expect_none"`

	MinHits int `json:"min_hits"`

	Absent []string `json:"absent"`

	WindowHas []string `json:"window_has"`

	Then *searchCase `json:"then"`

	Scope *scopeCase `json:"scope"`
	Note  string     `json:"note"`
}

type scopeCase struct {
	FromTask   string   `json:"from_task"`
	Expect     []string `json:"expect"`
	ExpectNone bool     `json:"expect_none"`
}

type result struct {
	Case    searchCase
	Rank    int
	Subject bool
	Found   bool
	OK      bool
	Why     []string
}

func TestTheRecordSearchBaseline(t *testing.T) {
	r := loadRecord(t)
	cases := loadCases(t)
	results := make([]result, 0, len(cases))
	for _, c := range cases {
		results = append(results, r.run(t, c))
	}
	board := scoreboard(r, results)
	for _, line := range strings.Split(board, "\n") {
		t.Log(line)
	}
	for _, got := range results {
		if !got.OK {

			t.Errorf("%s (%s) — %q: %s\n    %s", got.Case.Name, got.Case.Family,
				got.Case.Ask, strings.Join(got.Why, "; "), got.Case.Note)
		}
	}
	keepBaseline(t, board)
}

func TestTheRecencyListMovesNoBaselineCaseDown(t *testing.T) {
	r := loadRecord(t)
	for _, c := range loadCases(t) {
		r.recency = 0
		before := r.run(t, c)
		r.recency = store.RecencyWeight
		after := r.run(t, c)
		t.Logf("%s: rank %d by match alone, %d with recency", c.Name, before.Rank, after.Rank)
		if before.OK && !after.OK {
			t.Errorf("%s (%s): held by match alone and fails with recency: %s",
				c.Name, c.Family, strings.Join(after.Why, "; "))
		}
		if before.Rank > 0 && (after.Rank == 0 || after.Subject != before.Subject ||
			after.Rank > before.Rank) {
			t.Errorf("%s (%s): rank %d (subject %v) by match alone and %d (subject %v) with recency",
				c.Name, c.Family, before.Rank, before.Subject, after.Rank, after.Subject)
		}
	}
}

func loadCases(t *testing.T) []searchCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "searchcases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []searchCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatal("the suite has no cases")
	}
	return file.Cases
}

func (r *record) run(t *testing.T, c searchCase) result {
	t.Helper()
	got := result{Case: c, OK: true}
	answer, err := r.db.Search(context.Background(),
		store.SearchQuery{Text: c.Query, Words: terms(c.Query), Recency: r.recency})
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	hits := answer.Hits
	top := r.top(hits, c.K)
	subjects := r.top(answer.Subjects, c.K)
	got.Rank, got.Found = r.rankOf(hits, c.Expect)
	if !got.Found || got.Rank > len(top) {
		got.Rank = 0
	}
	if got.Rank == 0 {
		if rank, found := r.rankOf(answer.Subjects, c.Expect); found && rank <= len(subjects) {
			got.Rank, got.Found, got.Subject = rank, true, true
		}
	}

	inTop := map[string]bool{}
	for _, where := range append(top, subjects...) {
		inTop[where] = true
	}
	missing, hit := []string{}, []string{}
	for _, ref := range c.Expect {
		if inTop[r.where[ref]] {
			hit = append(hit, ref)
		} else {
			missing = append(missing, ref)
		}
	}
	switch {
	case c.ExpectMiss && len(hit) > 0:
		got.fail("%s was expected to be out of reach and came back at %d", hit[0], got.Rank)
	case !c.ExpectMiss && len(missing) > 0:
		got.fail("%s is not in the top %d: %s", strings.Join(missing, ", "), c.K, r.names(top))
	}
	for _, ref := range c.Absent {
		if inTop[r.where[ref]] {
			got.fail("%s should not be in the top %d", ref, c.K)
		}
	}
	if c.ExpectNone && len(hits)+len(answer.Subjects) > 0 {
		got.fail("expected nothing and got %d hits and %d subjects: %s", len(hits),
			len(answer.Subjects), r.names(append(top, subjects...)))
	}
	if c.MinHits > 0 && len(hits) < c.MinHits {
		got.fail("expected at least %d hits and got %d", c.MinHits, len(hits))
	}
	if len(c.WindowHas) > 0 {
		r.checkWindow(&got, c)
	}
	if c.Scope != nil {
		r.checkScope(t, &got, c)
	}
	if c.Then != nil {
		second := r.run(t, *c.Then)
		if !second.OK {
			got.fail("the second search: %s", strings.Join(second.Why, "; "))
		}
	}
	return got
}

func (r *record) checkWindow(got *result, c searchCase) {
	if len(c.Expect) == 0 {
		return
	}
	want := r.where[c.Expect[0]]
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(SearchTheRecord(context.Background(), r.db,
		schema.SearchRecordArgs{Query: c.Query})), &answer); err != nil {
		got.fail("the record answered %v", err)
		return
	}
	shown := ""
	for _, one := range answer.Hits {
		if one.ID == want || store.RecordMessage+":"+one.At == want {
			shown = one.Title + " " + one.Passage
			break
		}
	}
	for _, one := range answer.Subjects {
		if shown == "" && one.ID == want {
			shown = one.Title + " " + one.Passage
		}
	}
	if shown == "" {
		got.fail("%s is not one of the shown hits", c.Expect[0])
		return
	}
	for _, word := range c.WindowHas {
		if !strings.Contains(shown, word) {
			got.fail("the window of %s does not carry %q: %s", c.Expect[0], word, shown)
		}
	}
}

func (r *record) checkScope(t *testing.T, got *result, c searchCase) {
	t.Helper()
	task, ok := r.tasks[c.Scope.FromTask]
	if !ok {
		t.Fatalf("%s: there is no task %q in the fixture", c.Name, c.Scope.FromTask)
	}
	args, err := json.Marshal(schema.SearchRecordArgs{Query: c.Query, Task: task})
	if err != nil {
		t.Fatal(err)
	}
	set := &Set{Store: r.db, TaskID: task}
	out, err := set.Call(context.Background(), schema.SearchRecord, args)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	if c.Scope.ExpectNone && len(answer.Hits) > 0 {
		got.fail("the task filter reached outside %s: %s", c.Scope.FromTask, oneLine(out))
	}
	for _, ref := range c.Scope.Expect {
		carried := false
		for _, one := range answer.Hits {
			if one.ID == r.where[ref] {
				carried = true
			}
		}
		if !carried {
			got.fail("the task filter did not find %s in %s: %s",
				ref, c.Scope.FromTask, oneLine(out))
		}
	}
}

func (r *record) top(hits []store.RecordHit, k int) []string {
	if k <= 0 || k > len(hits) {
		k = len(hits)
	}
	out := make([]string, 0, k)
	for _, hit := range hits[:k] {
		out = append(out, addressOf(hit))
	}
	return out
}

func (r *record) rankOf(hits []store.RecordHit, expect []string) (int, bool) {
	for _, ref := range expect {
		for i, hit := range hits {
			if addressOf(hit) == r.where[ref] {
				return i + 1, true
			}
		}
	}
	return 0, false
}

func (r *record) names(where []string) string {
	out := make([]string, 0, len(where))
	for _, one := range where {
		out = append(out, r.ref(one))
	}
	return strings.Join(out, ", ")
}

func (got *result) fail(format string, args ...any) {
	got.OK = false
	got.Why = append(got.Why, fmt.Sprintf(format, args...))
}

func scoreboard(r *record, results []result) string {
	type tally struct {
		cases, scored, found, held int
		wants                      []string
	}
	families, order := map[string]*tally{}, []string{}
	for _, got := range results {
		t, seen := families[got.Case.Family]
		if !seen {
			t = &tally{}
			families[got.Case.Family] = t
			order = append(order, got.Case.Family)
		}
		t.cases++
		if len(got.Case.Expect) > 0 {
			t.scored++
		}
		if got.Rank > 0 {
			t.found++
		}
		if got.OK {
			t.held++
		}
		if want := wantOf(got.Case); !has(t.wants, want) {
			t.wants = append(t.wants, want)
		}
	}
	sort.Strings(order)
	var b strings.Builder
	b.WriteString("| family | cases | hit@k | expected | holds |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, family := range order {
		t := families[family]

		rate := "—"
		if t.scored > 0 {
			rate = fmt.Sprintf("%d/%d", t.found, t.scored)
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %d/%d |\n",
			family, t.cases, rate, strings.Join(t.wants, ", "), t.held, t.cases)
	}
	b.WriteString("\n| case | family | query | k | expected | rank |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, got := range results {
		rank := "—"
		if got.Rank > 0 {
			rank = fmt.Sprintf("%d", got.Rank)
		}
		if got.Subject {
			rank = "subject " + rank
		}
		fmt.Fprintf(&b, "| %s | %s | `%s` | %s | %s | %s |\n",
			got.Case.Name, got.Case.Family, got.Case.Query, atMost(got.Case.K),
			wantOf(got.Case), rank)
	}
	return strings.TrimRight(b.String(), "\n")
}

func wantOf(c searchCase) string {
	switch {
	case c.ExpectMiss:
		return "miss"
	case c.ExpectNone:
		return "nothing"
	case len(c.Expect) == 0 && c.MinHits > 0:
		return "flood"
	}
	return "hit"
}

func has(list []string, word string) bool {
	for _, one := range list {
		if one == word {
			return true
		}
	}
	return false
}

func atMost(k int) string {
	if k <= 0 {
		return "—"
	}
	return fmt.Sprintf("%d", k)
}

const (
	baselineDoc = "../../docs/SEARCH-BASELINE.md"
	boardOpen   = "<!-- scoreboard:start -->"
	boardClose  = "<!-- scoreboard:end -->"
)

func keepBaseline(t *testing.T, board string) {
	t.Helper()
	raw, err := os.ReadFile(baselineDoc)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(raw), boardOpen)
	if !found {
		t.Fatalf("%s has no %s mark", baselineDoc, boardOpen)
	}
	was, after, found := strings.Cut(rest, boardClose)
	if !found {
		t.Fatalf("%s has no %s mark", baselineDoc, boardClose)
	}
	now := "\n\n" + board + "\n\n"
	if os.Getenv("WRITE_SEARCH_BASELINE") == "1" {
		if err := os.WriteFile(baselineDoc,
			[]byte(before+boardOpen+now+boardClose+after), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Fatal("the baseline was rewritten; run again without WRITE_SEARCH_BASELINE")
	}
	if was != now {
		out := filepath.Join(os.TempDir(), "search-baseline-now.md")
		_ = os.WriteFile(out, []byte(board+"\n"), 0o600)
		t.Errorf("the scoreboard in %s is not what the record answers now; "+
			"the measured one was written to %s", baselineDoc, out)
	}
}
