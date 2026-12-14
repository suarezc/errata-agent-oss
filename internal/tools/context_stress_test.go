package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/stress"
)

func stressSet(t *testing.T, bodies ...string) *Set {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	task, err := db.CreateTask("what time does the reading room close?", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	// A saved page's body is not word-indexed; a stress
	// fixture that buries a fact in body text needs a kind that still is.
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the pages", Brief: "buried facts"})
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		if _, err := db.AddArtifact(store.ArtifactInput{
			TaskID: task.ID, StepID: step.ID, Kind: store.KindDraft,
			Title: fmt.Sprintf("Page %02d", i+1), Body: body,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return &Set{Store: db, TaskID: task.ID}
}

func firstPassage(t *testing.T, out string) string {
	t.Helper()
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("the search answered with %q: %v", out, err)
	}
	if len(answer.Hits) == 0 {
		t.Fatalf("the search answered with no passage at all: %q", out)
	}
	return answer.Hits[0].Passage
}

func (s *Set) searchTask(query string) (string, error) {
	args, _ := json.Marshal(schema.SearchRecordArgs{Query: query, Task: s.TaskID})
	return s.Call(context.Background(), schema.SearchRecord, args)
}

func TestUnderStressSearchFindsTheParagraphBuriedInHalfAMillionCharacters(t *testing.T) {
	fact := stress.Facts[0]
	body, at := stress.Buried(401, 500_000, 300_000, fact.Text)
	set := stressSet(t, body)

	out, err := set.searchTask(fact.Query)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(stress.Line("search-1x500k", len(out), at))
	if got := firstPassage(t, out); got != fact.Text {
		t.Errorf("the first passage of a %d-character document is not the buried fact:\n%s",
			len(body), got)
	}
}

func TestUnderStressSearchFindsTheRightOneOfFortyDocuments(t *testing.T) {
	const documents, size = 40, 20_000
	bodies := make([]string, 0, documents)
	deepest := 0
	for i := 1; i <= documents; i++ {
		body, at := stress.Buried(int64(500+i), size, size*3/5, stress.NumberedFact(i).Text)
		bodies = append(bodies, body)
		if at > deepest {
			deepest = at
		}
	}
	set := stressSet(t, bodies...)

	total := 0
	for _, n := range []int{1, 17, 40} {
		fact := stress.NumberedFact(n)
		out, err := set.searchTask(fact.Query)
		if err != nil {
			t.Fatal(err)
		}
		total += len(out)
		if got := firstPassage(t, out); got != fact.Text {
			t.Errorf("a query for document %d came back with:\n%s", n, got)
		}
	}

	t.Log(stress.Line("search-40x20k", total, deepest))
}

func TestUnderStressSearchSaysWhenTheFactIsNotThereAtAll(t *testing.T) {
	body, _ := stress.Buried(402, 500_000, 300_000, stress.Facts[2].Text)
	set := stressSet(t, body)

	out, err := set.searchTask(stress.AbsentQuery)
	if err != nil {
		t.Fatal(err)
	}
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Status != schema.StatusOK || answer.Found != 0 || len(answer.Hits) != 0 {
		t.Errorf("search = %q, want it to answer with no passages", out)
	}
}

func TestUnderStressReadAnswersWithTheWholeOfAHalfMillionCharacterArtifact(t *testing.T) {
	fact := stress.Facts[0]
	body, at := stress.Buried(403, 500_000, 300_000, fact.Text)
	set := stressSet(t, body)

	pages, err := set.Store.ListArtifacts(set.TaskID)
	if err != nil || len(pages) == 0 {
		t.Fatalf("the task's own artifacts: %+v, %v", pages, err)
	}
	out, err := set.Run(context.Background(), schema.Read, pages[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(stress.Line("read-1x500k", len(out), at))
	if len(out) < len(body) {
		t.Errorf("read answered with %d characters of a %d-character body", len(out), len(body))
	}
	if !strings.Contains(out, fact.Text) {
		t.Error("read lost the fact buried in the middle")
	}
	if !strings.Contains(out, stress.LastParagraph(body)) {
		t.Error("read lost the last paragraph")
	}
}
