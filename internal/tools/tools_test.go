package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func setup(t *testing.T) (*Set, store.Task) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	task, err := s.CreateTask("shift the budget", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindSource, Title: "Q2 report",
		Body: "Revenue by channel\n\nInstagram ROAS was 4.1x, the highest of any channel.\n\n" +
			"schema.Search ROAS was 2.2x on twice the spend.",
	}); err != nil {
		t.Fatal(err)
	}
	return &Set{Store: s, TaskID: task.ID}, task
}

func (s *Set) inTask(t *testing.T, query string) (string, schema.SearchRecordResult) {
	t.Helper()
	args, _ := json.Marshal(schema.SearchRecordArgs{Query: query, Task: s.TaskID})
	out, err := s.Call(context.Background(), schema.SearchRecord, args)
	if err != nil {
		t.Fatal(err)
	}
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	return out, answer
}

// aReportDraft adds a KindDraft artifact under a step of its own: a saved
// page's body is not word-indexed, so a passage-window
// test needs a kind that still is.
func aReportDraft(t *testing.T, s *store.Store, taskID, title, body string) {
	t.Helper()
	step, err := s.AddStep(store.StepInput{
		TaskID: taskID, Kind: store.KindWorker, Title: "Read the report", Brief: "channels"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(store.ArtifactInput{
		TaskID: taskID, StepID: step.ID, Kind: store.KindDraft, Title: title, Body: body,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheTaskFilterAnswersWithPassages(t *testing.T) {
	set, task := setup(t)
	aReportDraft(t, set.Store, task.ID, "Q2 report",
		"Revenue by channel\n\nInstagram ROAS was 4.1x, the highest of any channel.\n\n"+
			"schema.Search ROAS was 2.2x on twice the spend.")
	out, _ := set.inTask(t, "instagram roas")
	if !strings.Contains(out, "4.1x") {
		t.Errorf("search_record = %q", out)
	}
	if strings.Contains(out, `"passage":"Revenue by channel"`) {
		t.Error("a passage with no term in it came back")
	}
}

func TestTheTaskFilterIsBestMatchFirstAndSaysWhatItLeft(t *testing.T) {
	set, task := setup(t)
	aReportDraft(t, set.Store, task.ID, "Q2 report",
		"Revenue by channel\n\nInstagram ROAS was 4.1x, the highest of any channel.\n\n"+
			"schema.Search ROAS was 2.2x on twice the spend.")
	for i := 0; i < RecordHits+3; i++ {
		aReportDraft(t, set.Store, task.ID, fmt.Sprintf("Channel note %02d", i),
			fmt.Sprintf("ROAS in week %02d, with the usual caveats about "+
				"attribution windows and the late conversions.", i))
	}
	out, answer := set.inTask(t, "instagram roas")
	if answer.Status != schema.StatusCut || answer.Found != 1+RecordHits+3 ||
		answer.Shown != RecordHits || len(answer.Hits) != RecordHits {
		t.Errorf("search_record does not say what it left: %s", out)
	}
	if answer.Hits[0].Passage != "Instagram ROAS was 4.1x, the highest of any channel." {
		t.Errorf("the first passage is not the one about both words: %q", answer.Hits[0].Passage)
	}
}

func TestTheTaskFilterSaysWhenNothingMatches(t *testing.T) {
	set, _ := setup(t)
	if out, _ := set.inTask(t, "shipping insurance"); out != `{"status":"ok"}` {
		t.Errorf("search_record = %q", out)
	}
}

func TestAWorkerReadsAnArtifactOfAnotherTask(t *testing.T) {
	set, _ := setup(t)
	set.Seat = schema.Worker
	own, err := set.Store.ListArtifacts(set.TaskID)
	if err != nil || len(own) != 1 {
		t.Fatalf("the task's own artifacts: %+v, %v", own, err)
	}
	out, err := set.Run(context.Background(), schema.Read, own[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Instagram ROAS") {
		t.Errorf("read = %q", out)
	}
	elsewhere, err := set.Store.AddArtifact(store.ArtifactInput{
		Kind: store.KindSource, Title: "somebody else's", Body: "another task's page",
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err = set.Run(context.Background(), schema.Read, elsewhere.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "another task's page") {
		t.Errorf("a worker could not read another task's artifact: %s", out)
	}
}

func TestAnUnknownToolIsAnswered(t *testing.T) {
	set, _ := setup(t)
	out, err := set.Run(context.Background(), "browse", "https://example.com")
	if err != nil {
		t.Fatalf("an unknown tool failed the step: %v", err)
	}
	if !strings.Contains(out, "no tool called") {
		t.Errorf("out = %q", out)
	}
}

type stubWeb struct{ asked string }

func (*stubWeb) Name() string { return "stub" }

func (w *stubWeb) Search(_ context.Context, query string) (string, error) {
	w.asked = query
	rows, err := json.Marshal(WebAnswer{Query: query, Results: []WebResult{{
		URL: "https://example.com/one", Site: "example.com",
		Title: "Example", Excerpt: "Found it. Twice.",
	}}})
	if err != nil {
		return "", err
	}
	return string(rows), nil
}

func TestTheWebToolAnswersWithWhatTheSearchFound(t *testing.T) {
	set, _ := setup(t)
	web := &stubWeb{}
	set.Web = web
	out, err := set.Run(context.Background(), "web", "instagram cpm 2026")
	if err != nil {
		t.Fatal(err)
	}
	if web.asked != "instagram cpm 2026" {
		t.Errorf("the search was asked %q", web.asked)
	}
	if !strings.Contains(out, "https://example.com/one") {
		t.Errorf("out = %q", out)
	}
}

func standing(t *testing.T, out string) schema.ReadResult {
	t.Helper()
	var answer schema.ReadResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestWebSearchSaysWhenThereIsNone(t *testing.T) {
	set, _ := setup(t)
	out, err := set.Run(context.Background(), "web", "instagram cpm 2026")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, schema.ReasonWebOffline) {
		t.Errorf("out = %q", out)
	}
}

func TestReadAndSearchRecordReachWhatTheStandingDocumentsDrawOn(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	task := func(goal string) store.Task {
		t.Helper()
		task, err := s.CreateTask(goal, store.Constraints{})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first, second := task("find restaurants"), task("do the museums")
	elsewhere := task("pick a printer")

	wrote := func(taskID string, kind store.ArtifactKind, title, body string) store.Artifact {
		t.Helper()
		a, err := s.AddArtifact(store.ArtifactInput{
			TaskID: taskID, StepID: "s1", Kind: kind, Title: title, Body: body,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	guide := wrote(first.ID, store.KindDraft, "Restaurant shortlist",
		"Lucia — Williamsburg, booked for the 11th.")
	source := wrote(first.ID, store.KindSource, "The hotel's own guide",
		"The concierge desk is open until midnight.")
	foreign := wrote(elsewhere.ID, store.KindDraft, "Printer quotes", "secret")

	trip, err := s.CreateStandingDocument(store.StandingInput{
		Title: "New York, October",
		Brief: "NYC, Oct 10–14, two of us, mid budget, no seafood",
		Notes: "Lucia is booked for the 11th (seen " + guide.ID + "). The concierge " +
			"desk keeps late hours (seen " + source.ID + ").",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddStep(store.StepInput{
		TaskID: second.ID, Kind: store.KindWorker, Title: "Read what we know",
		Brief: "read it", Inputs: []string{trip.ID},
	}); err != nil {
		t.Fatal(err)
	}

	set := &Set{Store: s, TaskID: second.ID}
	out, err := set.Run(context.Background(), schema.Read, guide.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Lucia — Williamsburg") {
		t.Errorf("reading what the document draws on answered %q", out)
	}
	out, err = set.Run(context.Background(), schema.Read, foreign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Printer quotes") {
		t.Errorf("read did not reach an artifact of another task: %q", out)
	}

	// A KindSource artifact's body is not word-indexed:
	// "concierge desk" is in the source's body only, so the search misses it,
	// but the body still answers a direct read.
	out, err = set.Run(context.Background(), schema.SearchRecord, "concierge desk")
	if err != nil {
		t.Fatal(err)
	}
	var found schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		t.Fatal(err)
	}
	for _, hit := range found.Hits {
		if hit.ID == source.ID {
			t.Errorf("search_record found a source by its body: %q", out)
		}
	}
	out, err = set.Run(context.Background(), schema.Read, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "until midnight") {
		t.Errorf("read does not answer with the source's body: %q", out)
	}

	out, err = set.Run(context.Background(), schema.Read, trip.ID)
	if err != nil {
		t.Fatal(err)
	}
	read := standing(t, out)
	for _, want := range []string{
		`<document id="` + trip.ID + `" title="New York, October"`,
		"NYC, Oct 10–14", "Lucia is booked for the 11th",
		"(seen " + guide.ID + ")", "(seen " + source.ID + ")",
	} {
		if !strings.Contains(read.Text, want) {
			t.Errorf("read does not answer with %q:\n%s", want, out)
		}
	}
	for _, gone := range []string{"<sources>", "<read>"} {
		if strings.Contains(read.Text, gone) {
			t.Errorf("read carries %s:\n%s", gone, out)
		}
	}

	out, err = set.Run(context.Background(), schema.Read, "d9")
	if err != nil {
		t.Fatal(err)
	}
	if missing := standing(t, out); missing.Status != schema.StatusNotFound {
		t.Errorf("reading a document nobody has answered %q", out)
	}
}

func TestReadReadsAnOpenTaskWhole(t *testing.T) {
	set, task := setup(t)
	db := set.Store
	landed, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the report", Brief: "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(landed.ID, store.StepDone,
		"Instagram is the one to move the budget to.", ""); err != nil {
		t.Fatal(err)
	}
	running, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Shift it", Brief: "shift",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimStep(running.ID); err != nil {
		t.Fatal(err)
	}

	whole := standing(t, ReadRecord(db, task.ID, func(stepID string) *prompts.Progress {
		if stepID != running.ID {
			t.Errorf("progress was read for %s, and only the claimed step has any", stepID)
		}
		return &prompts.Progress{Browser: "kernel", Host: "ads.example", Hands: 3}
	})).Text
	for _, want := range []string{
		`<task id="` + task.ID + `" status="open" opened="`,
		"<goal>shift the budget</goal>",
		`<step id="` + landed.ID + `" kind="worker" status="done">`,
		"<summary>Instagram is the one to move the budget to.</summary>",
		`<step id="` + running.ID + `" kind="worker" status="claimed">`,
		"<progress>worker kernel · on ads.example · 3 hands</progress>",
		"<summary>running</summary>",
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("the task read back does not carry %q:\n%s", want, whole)
		}
	}

	if out := standing(t, ReadRecord(db, "t999", nil)); out.Status != schema.StatusNotFound ||
		out.Kind != readTask {
		t.Errorf("an unknown task = %+v", out)
	}
}

func TestReadRoutesBothGenerationsOfAnID(t *testing.T) {
	set, _ := setup(t)
	for _, c := range []struct{ id, want string }{
		{"b1", readEntry},
		{"entry-01M2TES6J0QK7X3N5R9T4V6W1Y", readEntry},
		{"t15", readTask},
		{"task-01M2TES6J0QK7X3N5R9T4V6W1Y", readTask},

		{"a12", ""},
		{"artifact-01M2TES6J0QK7X3N5R9T4V6W1Y", ""},
		{"d1", ""},
		{"doc-01M2TES6J0QK7X3N5R9T4V6W1Y", ""},
		{"step-01M2TES6J0QK7X3N5R9T4V6W1Y", readStep},
		{"msg999", readMessage},
	} {
		out := standing(t, ReadRecord(set.Store, c.id, nil))
		if out.Status != schema.StatusNotFound || out.Kind != c.want || out.ID != c.id {
			t.Errorf("%s was read as %+v, want no %s", c.id, out, c.want)
		}
	}
}

func TestStandingReadResolvesAnOldIDThroughTheAliases(t *testing.T) {
	set, _ := setup(t)
	entry, err := set.Store.OpenEntry(store.EntryInput{Title: "tell them when it lands"})
	if err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", filepath.Join(set.Store.DataDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(
		"INSERT INTO id_aliases (old, new) VALUES (?, ?)", "b1", entry.ID); err != nil {
		t.Fatal(err)
	}
	if out := ReadRecord(set.Store, "b1", nil); !strings.Contains(out, entry.ID) ||
		!strings.Contains(out, "tell them when it lands") {
		t.Errorf("b1 was read as %q", out)
	}
}

func TestALedgerIDIsEitherGenerationAndNothingElse(t *testing.T) {
	for _, id := range []string{"b1", "b204", "entry-01M2TES6J0QK7X3N5R9T4V6W1Y"} {
		if !ledgerID.MatchString(id) {
			t.Errorf("%q is a ledger id", id)
		}
	}
	for _, id := range []string{"t15", "task-01M2TES6J0QK7X3N5R9T4V6W1Y", "bond", "b"} {
		if ledgerID.MatchString(id) {
			t.Errorf("%q is not a ledger id", id)
		}
	}
}
