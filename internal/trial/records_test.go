package trial

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/metrics"
)

func TestTheRecordCarriesTheAgentsOwnRollup(t *testing.T) {
	fake := newAgent(t)
	dir := t.TempDir()
	at := &clock{at: time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: dir, Poll: time.Millisecond,
		Label: "ablation B", Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "checkout-expiry-r2", Goal: "Book the room."}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if fake.rollupFor != "t1" {
		t.Errorf("the rollup was asked for %q", fake.rollupFor)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "20260904-200000-checkout-expiry-r2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.Metrics == nil {
		t.Fatal("the record carries no rollup")
	}
	if record.Metrics.KeyPresses != 7 {
		t.Errorf("rollup = %+v", record.Metrics)
	}

	if record.Metrics.Label != "ablation B" || record.Metrics.Condition != "checkout-expiry" {
		t.Errorf("label = %q, condition = %q", record.Metrics.Label, record.Metrics.Condition)
	}
	if record.Keys() != 7 || record.Calls() != 22 || record.ActionCount() != 9 {
		t.Errorf("the record reads its own rollup as %d keys, %d calls, %d actions",
			record.Keys(), record.Calls(), record.ActionCount())
	}
	if records[0].Metrics == nil {
		t.Errorf("the returned record has no rollup either")
	}
}

func TestAFixtureIsTheNameWithoutTheRun(t *testing.T) {
	for name, want := range map[string]string{
		"checkout-expiry-r2": "checkout-expiry",
		"checkout-expiry":    "checkout-expiry",
		"login-in-frame-r12": "login-in-frame",
		"a-r2-thing":         "a-r2-thing",
	} {
		if got := Fixture(name); got != want {
			t.Errorf("Fixture(%q) = %q, want %q", name, got, want)
		}
	}
}

func filed(t *testing.T, dir, stamp, name, label, status string, passed, total int,
	rollup *metrics.Task) {
	t.Helper()
	record := Record{
		Name: name, Label: label, TaskID: "t" + stamp[len(stamp)-2:], Status: status,
		StartedAt: "2026-09-04T20:00:00Z", WallMs: 120_000, Wall: "2m0s",
		Ledger:  &metrics.Ledger{Site: "http://127.0.0.1:3961", Passed: passed, Total: total},
		Metrics: rollup,
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stamp+"-"+name+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheTrialsAndCompareTables(t *testing.T) {
	dir := t.TempDir()
	rollup := func(calls, actions, keys int) *metrics.Task {
		return &metrics.Task{Calls: calls, Actions: actions, KeyPresses: keys,
			FoundBy: map[string]int{"id": keys, "ref/held": 1}}
	}
	filed(t, dir, "20260904-200100", "checkout-expiry-r1", "A", "closed", 4, 4, rollup(20, 6, 3))
	filed(t, dir, "20260904-200200", "checkout-expiry-r2", "A", "closed", 3, 4, rollup(30, 8, 5))
	filed(t, dir, "20260904-200300", "checkout-expiry-r1", "B", "stalled", 1, 4, rollup(50, 12, 20))
	filed(t, dir, "20260904-200400", "login-in-frame-r1", "B", "closed", 4, 4, rollup(10, 2, 0))

	records, err := LoadRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 4 {
		t.Fatalf("records = %d", len(records))
	}

	trials := TrialsTable(records)

	if !strings.Contains(trials,
		"A — 2 run(s), 2 closed (2 clean), ledger 7/8, record 0/0, "+
			"50 calls, 14 actions, 8 keys") {
		t.Errorf("the trials table does not total A:\n%s", trials)
	}
	if !strings.Contains(trials, "B — 2 run(s), 1 closed (1 clean), ledger 5/8, record 0/0") {
		t.Errorf("the trials table does not total B:\n%s", trials)
	}
	for _, want := range []string{"checkout-expiry-r2", "login-in-frame-r1",
		"http://127.0.0.1:3961"} {
		if !strings.Contains(trials, want) {
			t.Errorf("the trials table does not say %q:\n%s", want, trials)
		}
	}

	compare := CompareTable(records, []string{"A", "B"})
	if !strings.Contains(compare, "checkout-expiry") || !strings.Contains(compare, "login-in-frame") {
		t.Errorf("the compare table is not per fixture:\n%s", compare)
	}
	if !strings.Contains(compare, "25.0") {
		t.Errorf("A's mean of 20 and 30 calls is not 25.0:\n%s", compare)
	}
	if !strings.Contains(compare, "50.0") {
		t.Errorf("B's one run of 50 calls is not its mean:\n%s", compare)
	}
	if !strings.Contains(compare, "ref/held") {
		t.Errorf("the compare table does not say how the presses found their controls:\n%s",
			compare)
	}

	if only := CompareTable(records, []string{"A"}); strings.Contains(only, "\nB ") ||
		strings.Contains(only, "login-in-frame") {
		t.Errorf("comparing A alone brought B along:\n%s", only)
	}
	if CompareTable(nil, nil) != "Nothing to compare." {
		t.Errorf("an empty comparison = %q", CompareTable(nil, nil))
	}
	if TrialsTable(nil) != "No trial records." {
		t.Errorf("an empty trials table = %q", TrialsTable(nil))
	}
}

func TestARecordWithNoRollupStillCounts(t *testing.T) {
	dir := t.TempDir()
	record := Record{Name: "old-r1", Label: "base", Status: StatusClosed, TaskID: "t9",
		Usage: Total{ModelCalls: 11, Actions: 4}}
	raw, _ := json.MarshalIndent(record, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "20260901-100000-old-r1.json"),
		raw, 0o644); err != nil {
		t.Fatal(err)
	}
	records, err := LoadRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Calls() != 11 || records[0].ActionCount() != 4 || records[0].Keys() != 0 {
		t.Errorf("calls = %d, actions = %d, keys = %d",
			records[0].Calls(), records[0].ActionCount(), records[0].Keys())
	}
}
