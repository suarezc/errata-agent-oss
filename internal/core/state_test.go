package core

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func TestTheStateIsTheWorkInFlightAndWhatCameOfTheRest(t *testing.T) {
	c := loop(t)
	greenpoint, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Greenpoint", Brief: "two of us, by the water",
	})
	if err != nil {
		t.Fatal(err)
	}
	running, err := c.Store.CreateTask(
		"find three apartments under $3,000", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	landed, err := c.Store.AddStep(store.StepInput{
		TaskID: running.ID, Kind: store.KindWorker, Title: "Search the listings",
		Brief: "search",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(landed.ID, store.StepDone,
		"Four under $3,000, all in Greenpoint.", ""); err != nil {
		t.Fatal(err)
	}
	claimed, err := c.Store.AddStep(store.StepInput{
		TaskID: running.ID, Kind: store.KindWorker, Title: "Book the viewings",
		Brief: "book them",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Store.ClaimStep(claimed.ID); err != nil || !got {
		t.Fatalf("claim = %v, %v", got, err)
	}
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{Timezone: pointer("America/New_York")}); err != nil {
		t.Fatal(err)
	}

	done, err := c.Store.CreateTask("when does my prescription run out", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: done.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "It runs out on the 19th; the pharmacy will refill it from the 16th.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.SetTaskStatus(done.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Tasks) != 1 || state.Tasks[0].ID != running.ID {
		t.Fatalf("tasks = %+v", state.Tasks)
	}
	task := state.Tasks[0]
	if task.Status != string(store.TaskOpen) {
		t.Errorf("the task is %+v", task)
	}

	if len(state.Standing) != 1 || state.Standing[0].Title != "Greenpoint" {
		t.Fatalf("standing = %+v", state.Standing)
	}
	if len(task.Steps) != 2 {
		t.Fatalf("steps = %+v", task.Steps)
	}

	if task.Steps[0].Summary != "Four under $3,000, all in Greenpoint." {
		t.Errorf("the step that landed = %+v", task.Steps[0])
	}
	if task.Steps[1].Status != string(store.StepClaimed) || task.Steps[1].Summary != "running" {
		t.Errorf("the step that is running = %+v", task.Steps[1])
	}
	if len(state.Recent) != 1 || state.Recent[0].ID != done.ID ||
		!strings.HasPrefix(state.Recent[0].Answer, "It runs out on the 19th") {
		t.Fatalf("recent = %+v", state.Recent)
	}
	if state.Recent[0].ClosedAt == "" {
		t.Errorf("a closed task with no closed-at: %+v", state.Recent[0])
	}

	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title:   "Find three apartments under $3,000 in Greenpoint",
		Carrier: task.Steps[1].ID, TaskID: running.ID})
	if err != nil {
		t.Fatal(err)
	}
	if state, err = c.State(); err != nil {
		t.Fatal(err)
	}
	rows := openEntries(t, c)
	if len(rows) != 1 || rows[0].Entry != entry.ID ||
		rows[0].Status != string(store.EntryPending) ||
		rows[0].Holder != store.HolderYou || rows[0].Task != running.ID ||
		rows[0].Title != "Find three apartments under $3,000 in Greenpoint" {
		t.Errorf("the open list does not carry the entry: %+v", rows)
	}
	if held := standingRows(t, c); len(held) != 1 || held[0].Document != greenpoint.ID ||
		held[0].Title != "Greenpoint" {
		t.Errorf("standing_list does not name the document: %+v", held)
	}

	rendered := LoopState(state)
	for _, gone := range []string{"<state>", "<item id=", "<standing>", "<document id=",
		"two of us, by the water", "<summary>", "<step id=", "<recent>", done.ID,
		`id="` + running.ID + `"`} {
		if strings.Contains(rendered, gone) {
			t.Errorf("the head carries %q:\n%s", gone, rendered)
		}
	}

	whole := wholeOf(t, tools.ReadRecord(c.Store, running.ID, c.stepProgress))
	for _, want := range []string{
		"<summary>Four under $3,000, all in Greenpoint.</summary>",

		`status="claimed"`,
		"<summary>running</summary>",
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("the task read back does not carry %q:\n%s", want, whole)
		}
	}
}

func TestAClosedTasksAnswerIsClippedIntoTheState(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("write up the quarter", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: strings.Repeat("x", AnswerChars+500),
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Recent) != 1 {
		t.Fatalf("recent = %+v", state.Recent)
	}
	if got := len([]rune(state.Recent[0].Answer)); got != AnswerChars {
		t.Errorf("the answer is %d characters, want %d", got, AnswerChars)
	}
}

func TestAClosedTasksAnswerCarriesTheActsBehindIt(t *testing.T) {
	c := loop(t)
	worked, err := c.Store.CreateTask("what does the lease say about pets", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: worked.ID, Kind: store.KindWorker, Title: "Read the lease", Brief: "read it",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Store.AddStepUsage(step.ID, store.Usage{ToolCalls: 2, Actions: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(step.ID, store.StepDone, "Read it.", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: worked.ID, StepID: step.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "Cats are fine; dogs need the landlord in writing.",
	}); err != nil {
		t.Fatal(err)
	}

	recalled, err := c.Store.CreateTask("good Indian near Pekin", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: recalled.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "Try Tandoori Grill — about 25 minutes.",
	}); err != nil {
		t.Fatal(err)
	}

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Recent) != 2 {
		t.Fatalf("recent = %+v", state.Recent)
	}
	if state.Recent[0].Acts != 3 || state.Recent[1].Acts != 0 {
		t.Fatalf("acts = %d and %d, want 3 and 0",
			state.Recent[0].Acts, state.Recent[1].Acts)
	}

	rendered := LoopState(state)
	for _, gone := range []string{"<answer", worked.ID, recalled.ID} {
		if strings.Contains(rendered, gone) {
			t.Errorf("the head carries %q, which is over:\n%s", gone, rendered)
		}
	}
}

func TestATaskIsOpenedOverADocumentOfAnotherTask(t *testing.T) {
	c := loop(t)
	earlier, err := c.Store.CreateTask("find three apartments", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: earlier.ID, Kind: store.KindWorker, Title: "Search", Brief: "search",
	})
	if err != nil {
		t.Fatal(err)
	}
	document, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: earlier.ID, StepID: step.ID, Kind: store.KindEvidence,
		Title: "Four flats", Body: "14 Maple St — $2,850",
	})
	if err != nil {
		t.Fatal(err)
	}

	task, err := c.CreateTask("send the links", store.Constraints{}, []string{document.ID})
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := c.Store.ListArtifacts(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].Meta["from"] != document.ID ||
		!strings.Contains(artifacts[0].Body, "14 Maple St") {
		t.Fatalf("the new task holds %+v", artifacts)
	}

	if _, err := c.CreateTask("send the links", store.Constraints{},
		[]string{"a404"}); err == nil {
		t.Error("a task was opened over an artifact that is not there")
	}
	report, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: earlier.ID, Kind: store.KindReport, Title: "Report", Body: "the accounting",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTask("send the links", store.Constraints{},
		[]string{report.ID}); err == nil {
		t.Error("a task was opened over the closing report")
	}
}

func pointer(value string) *string { return &value }

func standingRows(t *testing.T, c *Core) []schema.StandingRow {
	t.Helper()
	var got schema.StandingListResult
	if err := json.Unmarshal([]byte(tools.ListStanding(c.Store)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != schema.StatusOK {
		t.Fatalf("standing_list = %+v", got)
	}
	return got.Documents
}
