package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/metrics"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
	"errata-agent/internal/turnlog"
)

type metricsAnswer struct {
	Tasks  []metrics.Task `json:"tasks"`
	Trials []trial.Record `json:"trials"`
}

func TestMetricsCountsTheTaskThatRan(t *testing.T) {
	c := newClient(t, spendScript()...)
	task := c.ingest(spendBrief)
	c.core.Wait()

	var answer metricsAnswer
	c.do(http.MethodGet, "/metrics.json", nil, http.StatusOK, &answer)
	if len(answer.Tasks) != 1 {
		t.Fatalf("tasks = %d, want the one that ran", len(answer.Tasks))
	}
	rolled := answer.Tasks[0]
	if rolled.ID != task.ID || rolled.Goal != task.Goal {
		t.Fatalf("rollup = %+v", rolled)
	}

	if rolled.Calls == 0 || rolled.CallsByRole[turnlog.SeatAgent] == 0 {
		t.Errorf("calls = %d by role %v", rolled.Calls, rolled.CallsByRole)
	}
	if rolled.Steps == 0 || len(rolled.StepsDetail) != rolled.Steps {
		t.Errorf("steps = %d, detail = %d", rolled.Steps, len(rolled.StepsDetail))
	}
	if rolled.InputTokens == 0 || rolled.CostUSD <= 0 {
		t.Errorf("tokens = %d, cost = %v", rolled.InputTokens, rolled.CostUSD)
	}

	split := rolled.WallSplit
	if sum := split.Model + split.Browser + split.Tools + split.Dispatch +
		split.Other; rolled.WallMs <= 0 || sum != rolled.WallMs {
		t.Errorf("the split %+v does not account for the wall of %d", split, rolled.WallMs)
	}

	var one metricsAnswer
	c.do(http.MethodGet, "/metrics.json?task="+task.ID, nil, http.StatusOK, &one)
	if len(one.Tasks) != 1 || one.Tasks[0].ID != task.ID {
		t.Fatalf("?task= answered with %+v", one.Tasks)
	}

	if message := c.errorFrom(http.MethodGet, "/metrics.json?since=lunchtime", nil,
		http.StatusBadRequest); !strings.Contains(message, "since") {
		t.Errorf("the refusal reads %q", message)
	}
	if message := c.errorFrom(http.MethodGet, "/metrics.json?until=teatime", nil,
		http.StatusBadRequest); !strings.Contains(message, "until") {
		t.Errorf("the refusal reads %q", message)
	}

	today := time.Now().UTC().Format("2006-01-02")
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	var inside, outside metricsAnswer
	c.do(http.MethodGet, "/metrics.json?until="+today, nil, http.StatusOK, &inside)
	if len(inside.Tasks) != 1 {
		t.Errorf("?until=%s left out the task that ran today", today)
	}
	c.do(http.MethodGet, "/metrics.json?until="+yesterday, nil, http.StatusOK, &outside)
	if len(outside.Tasks) != 0 {
		t.Errorf("?until=%s kept a task created after it: %+v", yesterday, outside.Tasks)
	}

	if code := record(c.server, authless(http.MethodGet, "/metrics.html")).Code; code != 200 {
		t.Errorf("/metrics.html = %d", code)
	}
	if code := record(c.server, authless(http.MethodGet, "/metrics.json")).Code; code != 401 {
		t.Errorf("/metrics.json without a token = %d, want 401", code)
	}
}

func TestTrialsListsTheRecordsOnDisk(t *testing.T) {
	c := newClient(t)

	var empty []trial.Record
	c.do(http.MethodGet, "/trials", nil, http.StatusOK, &empty)
	if len(empty) != 0 {
		t.Fatalf("trials = %+v", empty)
	}

	dir := filepath.Join(c.dir, trial.RecordsSubdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	record := trial.Record{
		Name: "checkout-expiry-r1", Label: "ablation B", TaskID: "t64",
		Status: trial.StatusClosed, StartedAt: "2026-09-04T20:00:00Z", WallMs: 195_000,
		Ledger: &metrics.Ledger{Site: "http://127.0.0.1:3961", Passed: 4, Total: 4},
		Metrics: &metrics.Task{ID: "t64", Calls: 16, Actions: 5, KeyPresses: 2,
			Label: "ablation B", Condition: "checkout-expiry"},
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "20260904-200000-checkout-expiry-r1.json"),
		raw, 0o644); err != nil {
		t.Fatal(err)
	}

	var listed []trial.Record
	c.do(http.MethodGet, "/trials", nil, http.StatusOK, &listed)
	if len(listed) != 1 || listed[0].Name != "checkout-expiry-r1" {
		t.Fatalf("trials = %+v", listed)
	}
	if listed[0].Metrics == nil || listed[0].Metrics.KeyPresses != 2 {
		t.Errorf("the record's own rollup did not survive the round trip: %+v", listed[0].Metrics)
	}
	if listed[0].LedgerSite() != "http://127.0.0.1:3961" {
		t.Errorf("site = %q", listed[0].LedgerSite())
	}

	var answer metricsAnswer
	c.do(http.MethodGet, "/metrics.json", nil, http.StatusOK, &answer)
	if len(answer.Trials) != 1 {
		t.Errorf("trials on /metrics.json = %+v", answer.Trials)
	}
}

func TestMetricsForATaskThatIsNotThere(t *testing.T) {
	c := newClient(t)
	var answer metricsAnswer
	c.do(http.MethodGet, "/metrics.json?task=t999", nil, http.StatusOK, &answer)
	if len(answer.Tasks) != 0 {
		t.Errorf("tasks = %+v", answer.Tasks)
	}
}

func TestMetricsAnswersToALedgerEntry(t *testing.T) {
	c := newClient(t)
	task, err := c.store.CreateTask("book a table at Lucia", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := c.store.OpenEntry(store.EntryInput{
		Title: "A table at Lucia is booked", TaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	loose, err := c.store.OpenEntry(store.EntryInput{Title: "Renew the passport"})
	if err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(c.dir, trial.RecordsSubdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{
		"20260904-200000-lucia-r1.json": task.ID,
		"20260904-200100-other-r1.json": "t404",
	} {
		raw, err := json.Marshal(trial.Record{Name: name, TaskID: id,
			Status: trial.StatusClosed, StartedAt: "2026-09-04T20:00:00Z"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var answer metricsAnswer
	c.do(http.MethodGet, "/metrics.json?entry="+entry.ID, nil, http.StatusOK, &answer)
	if len(answer.Tasks) != 1 || answer.Tasks[0].ID != task.ID {
		t.Fatalf("?entry= answered with %+v", answer.Tasks)
	}
	if len(answer.Trials) != 1 || answer.Trials[0].TaskID != task.ID {
		t.Fatalf("?entry= answered with the trials %+v", answer.Trials)
	}

	for _, id := range []string{loose.ID, "e404"} {
		var none metricsAnswer
		c.do(http.MethodGet, "/metrics.json?entry="+id, nil, http.StatusOK, &none)
		if len(none.Tasks) != 0 || len(none.Trials) != 0 {
			t.Errorf("?entry=%s answered with %+v / %+v", id, none.Tasks, none.Trials)
		}
	}
}
