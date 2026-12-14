package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func dataDir(t *testing.T, fixture string, seed func(*store.Store, string)) string {
	t.Helper()
	dir := t.TempDir()
	copyTree(t, filepath.Join("testdata", fixture), dir)

	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	task, err := db.CreateTask("read the bill", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "The bill", Brief: "read it",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := db.AddStepUsage(step.ID, store.Usage{
		ModelCalls: 10, InputTokens: 100000, CacheReadTokens: 99000, OutputTokens: 3000,
	}); err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(db, step.ID)
	}
	return dir
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func report(t *testing.T, dir string, args ...string) (string, bool) {
	t.Helper()
	var out bytes.Buffer
	failed, err := run(append([]string{"-data", dir}, args...), &out)
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), failed
}

func lineFor(t *testing.T, text, about string) string {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if strings.Contains(line, about) {
			return line
		}
	}
	t.Fatalf("no line about %q in:\n%s", about, text)
	return ""
}

func TestAHealthyDeployPassesEveryCheck(t *testing.T) {
	dir := dataDir(t, "healthy", func(db *store.Store, stepID string) {

		_ = db.Append(runner.EventWindowFreezing, store.EventIDs{StepID: stepID},
			map[string]any{"items": 40, "before": 130000, "budget": 120000,
				"cutoff": 40, "generation": 0})
		_ = db.Append(runner.EventWindowSquashed, store.EventIDs{StepID: stepID},
			map[string]any{"items": 40, "before": 130000, "after": 88000,
				"budget": 120000, "generation": 1})
	})
	text, failed := report(t, dir)
	if failed {
		t.Fatalf("a healthy directory failed:\n%s", text)
	}
	if n := strings.Count(text, "PASS"); n != 4 {
		t.Fatalf("%d checks passed, want 4:\n%s", n, text)
	}

	if got := lineFor(t, text, "prompt cache"); !strings.Contains(got, "10 of 10") {
		t.Errorf("the boundary line does not count the calls: %q", got)
	}
	if got := lineFor(t, text, "mostly cached"); !strings.Contains(got, "99.0%") {
		t.Errorf("the cached line does not give the ratio: %q", got)
	}
}

func TestTheDeployAsItWasFailsOnTheCacheAndOnTheRatio(t *testing.T) {
	dir := dataDir(t, "broken", nil)
	text, failed := report(t, dir)
	if !failed {
		t.Fatalf("the broken directory passed:\n%s", text)
	}
	boundary := lineFor(t, text, "prompt cache")
	if !strings.HasPrefix(boundary, "FAIL") || !strings.Contains(boundary, "0 of 10") {
		t.Errorf("the boundary check = %q", boundary)
	}

	ratio := lineFor(t, text, "mostly cached")
	if !strings.HasPrefix(ratio, "FAIL") || !strings.Contains(ratio, "136192 cached") ||
		!strings.Contains(ratio, "6.9%") {
		t.Errorf("the cached check = %q", ratio)
	}

	lower, _ := report(t, dir, "-cached-floor", "0.05")
	if got := lineFor(t, lower, "mostly cached"); !strings.HasPrefix(got, "PASS") {
		t.Errorf("the floor is not tunable: %q", got)
	}
}

func TestSquashesThatStartAndNeverFinishFail(t *testing.T) {
	dir := dataDir(t, "healthy", func(db *store.Store, stepID string) {
		ids := store.EventIDs{StepID: stepID}
		for i := 0; i < 4; i++ {
			_ = db.Append(runner.EventWindowFreezing, ids,
				map[string]any{"items": 40, "before": 246000, "budget": 120000,
					"cutoff": 40, "generation": i})
		}
	})
	text, failed := report(t, dir)
	if !failed {
		t.Fatalf("four squashes started and none finished, and it passed:\n%s", text)
	}
	got := lineFor(t, text, "squash")
	if !strings.HasPrefix(got, "FAIL") || !strings.Contains(got, "4 squashes started") {
		t.Errorf("the window check = %q", got)
	}
}

func TestASquashTheWriterRefusedIsFinished(t *testing.T) {
	dir := dataDir(t, "healthy", func(db *store.Store, stepID string) {
		ids := store.EventIDs{StepID: stepID}
		_ = db.Append(runner.EventWindowFreezing, ids,
			map[string]any{"items": 40, "before": 246000, "budget": 120000,
				"cutoff": 40, "generation": 0})
		_ = db.Append(core.EventMemoFailed, store.EventIDs{},
			map[string]any{"channel": "channel/main.jsonl", "generation": 0,
				"why": "the writer answered without calling compose"})
	})
	text, failed := report(t, dir)
	if failed {
		t.Fatalf("a squash the writer refused was read as unfinished:\n%s", text)
	}
	got := lineFor(t, text, "squash")
	if !strings.HasPrefix(got, "PASS") || !strings.Contains(got, "1 the writer refused") {
		t.Errorf("the window check = %q", got)
	}
}

func TestALedgerThatCountsACachedReadTwiceFails(t *testing.T) {

	dir := dataDir(t, "healthy", func(db *store.Store, stepID string) {
		_ = db.Append(runner.EventWindowFreezing, store.EventIDs{StepID: stepID},
			map[string]any{"items": 40, "before": 130000, "budget": 120000,
				"cutoff": 40, "generation": 0})
		_ = db.Append(runner.EventWindowSquashed, store.EventIDs{StepID: stepID},
			map[string]any{"items": 40, "before": 130000, "after": 88000,
				"budget": 120000, "generation": 1})
		step, err := db.AddStep(store.StepInput{
			TaskID: mustTask(t, db), Kind: store.KindWorker, Title: "The other one",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AddStepUsage(step.ID, store.Usage{
			ModelCalls: 1, InputTokens: 1000, CacheReadTokens: 900000, OutputTokens: 10,
		}); err != nil {
			t.Fatal(err)
		}
	})
	text, failed := report(t, dir)
	if !failed {
		t.Fatalf("a row reporting more cached than input passed:\n%s", text)
	}
	got := lineFor(t, text, "cached read once")
	if !strings.HasPrefix(got, "FAIL") || !strings.Contains(got, "900000") {
		t.Errorf("the ledger check = %q", got)
	}
}

func mustTask(t *testing.T, db *store.Store) string {
	t.Helper()
	tasks, err := db.ListTasks()
	if err != nil || len(tasks) == 0 {
		t.Fatalf("tasks = %v (%v)", tasks, err)
	}
	return tasks[0].ID
}

func TestTheCheckerRefusesADirectoryItWasNotGiven(t *testing.T) {
	var out bytes.Buffer
	if _, err := run(nil, &out); err == nil {
		t.Error("observe ran with no data directory")
	}
	if _, err := run([]string{"-data", t.TempDir(), "-turns", "0"}, &out); err == nil {
		t.Error("observe ran with no turns to read")
	}
}

func TestTheCheckerWritesNothingToTheDirectoryItReads(t *testing.T) {

	dir := dataDir(t, "healthy", nil)
	before := treeOf(t, dir)
	if _, err := run([]string{"-data", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if after := treeOf(t, dir); after != before {
		t.Errorf("the directory changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestADirectoryWithNoRecordIsRefusedRatherThanCreated(t *testing.T) {
	dir := t.TempDir()
	if _, err := run([]string{"-data", filepath.Join(dir, "nothing-here")},
		&bytes.Buffer{}); err == nil {
		t.Fatal("observe made a record where there was none")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("observe left %d things behind: %v", len(entries), entries)
	}
}

func treeOf(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		lines = append(lines, fmt.Sprintf("%s %d %s",
			path, info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func TestACorruptLineIsSkippedAndSaidRatherThanFatal(t *testing.T) {

	dir := dataDir(t, "corrupt", func(db *store.Store, stepID string) {
		_ = db.Append(runner.EventWindowSquashed, store.EventIDs{StepID: stepID},
			map[string]any{"exchanges": 4, "before": 130000, "after": 88000,
				"budget": 120000, "generation": 1})
	})
	text, failed := report(t, dir)
	if failed {
		t.Fatalf("the corrupt line failed a check:\n%s", text)
	}
	if !strings.Contains(text, "note  tasks/t1/steps/s1.jsonl: 1 unparseable line(s) skipped (first at line 2)") {
		t.Errorf("the skipped line is not said:\n%s", text)
	}
	if n := strings.Count(text, "PASS"); n != 4 {
		t.Fatalf("%d checks passed, want 4:\n%s", n, text)
	}
}
