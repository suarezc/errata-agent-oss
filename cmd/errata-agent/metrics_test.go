package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/metrics"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
)

func scriptedStore(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	task, err := db.CreateTask("Book the room at the test site.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.StepKind("browser"),
		Title: "Book it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddStepUsage(step.ID, store.Usage{ModelCalls: 4, Actions: 3,
		InputTokens: 30_000, OutputTokens: 2_000, WallMs: 60_000}); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(step.ID, store.StepDone, "Booked.", ""); err != nil {
		t.Fatal(err)
	}
	ids := store.EventIDs{TaskID: task.ID, StepID: step.ID}
	for _, written := range []struct {
		kind    string
		payload map[string]any
	}{
		{runner.EventRequestCompleted, map[string]any{"role": "worker", "durationMs": 1_000}},
		{runner.EventToolCalled, map[string]any{"tool": "vault_fill", "outputChars": 80}},
		{runner.EventCredentialUsed, map[string]any{
			"integration": "rooms.example", "stepId": step.ID}},
		{runner.EventBrowserIntent, map[string]any{"tool": metrics.NavigateTool,
			"detail": metrics.NavigateTool + ` {"url":"https://rooms.example/book"}`}},
		{runner.EventBrowserIntent, map[string]any{"tool": "press",
			"detail": `press {"key":"j"}`}},
		{runner.EventBrowserIntent, map[string]any{"tool": "press",
			"detail": `press {"key":"o"}`}},
		{runner.EventBrowserResult, map[string]any{"tool": "press", "foundBy": "id"}},
	} {
		if err := db.Append(written.kind, ids, written.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}
	return dir, task.ID
}

func TestTheTasksTableAndOneTasksRollup(t *testing.T) {
	dir, taskID := scriptedStore(t)

	out := &strings.Builder{}
	if err := printTasks(out, dir, "", "", false, false); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"id", "keys", "first-try", taskID, "closed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the tasks table does not say %q:\n%s", want, out)
		}
	}

	one := &strings.Builder{}
	if err := printTasks(one, dir, taskID, "", false, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{taskID + " · closed", "calls 1", "keys 2", "found by", "id",
		"steps", "browser"} {
		if !strings.Contains(one.String(), want) {
			t.Errorf("the rollup does not say %q:\n%s", want, one)
		}
	}

	asJSON := &strings.Builder{}
	if err := printTasks(asJSON, dir, taskID, "", true, false); err != nil {
		t.Fatal(err)
	}
	var rolled []metrics.Task
	if err := json.Unmarshal([]byte(asJSON.String()), &rolled); err != nil {
		t.Fatalf("%v in %s", err, asJSON)
	}
	if len(rolled) != 1 || rolled[0].KeyPresses != 2 ||
		rolled[0].Credentials["rooms.example"] != 1 || len(rolled[0].Spelled) != 1 {
		t.Errorf("the JSON = %+v", rolled)
	}

	uses := &strings.Builder{}
	if err := printTasks(uses, dir, "", "", false, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tools the model called", "vault_fill",
		"hands laid on a page", "credentials read", "rooms.example",
		"spelled one key at a time", "jo"} {
		if !strings.Contains(uses.String(), want) {
			t.Errorf("--uses does not say %q:\n%s", want, uses)
		}
	}

	if err := printTasks(&strings.Builder{}, dir, "", "lunchtime", false, false); err == nil {
		t.Error("--since lunchtime was accepted")
	}

	if err := printTasks(&strings.Builder{}, dir, "t999", "", false, false); err == nil {
		t.Error("a task that is not there was printed anyway")
	}
}

func TestTheTrialsAndCompareTablesFromADirectory(t *testing.T) {
	dir := t.TempDir()
	for _, run := range []struct {
		stamp, name, label string
		calls, keys        int
	}{
		{"20260904-200100", "checkout-expiry-r1", "A", 20, 3},
		{"20260904-200200", "checkout-expiry-r1", "B", 50, 20},
	} {
		record := trial.Record{
			Name: run.name, Label: run.label, TaskID: "t1", Status: trial.StatusClosed,
			StartedAt: "2026-09-04T20:00:00Z", WallMs: 120_000, Wall: "2m0s",
			Ledger: &metrics.Ledger{Site: "http://127.0.0.1:3961", Passed: 4, Total: 4},
			Metrics: &metrics.Task{Calls: run.calls, Actions: 6, KeyPresses: run.keys,
				FoundBy: map[string]int{"id": run.keys}},
		}
		raw, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, run.stamp+"-"+run.name+".json"),
			raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out := &strings.Builder{}
	if err := printTrials(out, dir, "", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "A — 1 run(s)") ||
		!strings.Contains(out.String(), "B — 1 run(s)") {
		t.Errorf("the trials table:\n%s", out)
	}

	compared := &strings.Builder{}
	if err := printTrials(compared, dir, "A,B", false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"checkout-expiry", "20.0", "50.0", "id 20"} {
		if !strings.Contains(compared.String(), want) {
			t.Errorf("the compare table does not say %q:\n%s", want, compared)
		}
	}

	if err := printTrials(&strings.Builder{}, t.TempDir(), "", false); err == nil {
		t.Error("an empty directory printed a table")
	}
}
