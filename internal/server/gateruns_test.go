package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"errata-agent/internal/trial"
)

type gateAnswer struct {
	Pin     trial.Gate         `json:"pin"`
	Runs    []trial.GateRun    `json:"runs"`
	Run     *trial.GateRun     `json:"run"`
	Records *trial.GateRecords `json:"records"`
}

func TestTheGateRunsAreListedAndReadBackOneAtATime(t *testing.T) {
	dir := t.TempDir()
	writeGateRecord(t, dir, "abc1234-20260912T000000Z", "reads", "pick-one", trial.Record{
		Name: "pick-one", Goal: "pick one of the two", Status: trial.StatusClosed,
		TaskID:    "t-pick-one",
		StartedAt: "2026-09-12T03:00:00Z", FinishedAt: "2026-09-12T03:02:00Z", WallMs: 120000,
		Road: &trial.RoadReading{Passed: 1, Total: 2, Checks: []trial.RoadResult{
			{Name: "picked one", Want: "one pick", Got: "one pick", Passed: true},
			{Name: "asked nothing back", Want: "no question", Got: "a question", Passed: false},
		}},
		Steps: []trial.Step{{ID: "s1", Kind: "reader", Title: "read the two", Status: "done"}},
		Usage: trial.Total{CostUSD: 0.42, ModelCalls: 3, ToolCalls: 5},
	})
	c := newClientIn(t, dir)

	var listed gateAnswer
	c.do(http.MethodGet, "/gate.json", nil, http.StatusOK, &listed)
	if len(listed.Runs) != 1 {
		t.Fatalf("the runs are %+v", listed.Runs)
	}
	run := listed.Runs[0]
	if run.Name != "abc1234-20260912T000000Z" || run.Commit != "abc1234" {
		t.Errorf("the run is %q at %q", run.Name, run.Commit)
	}
	if run.Conditions != 1 || run.Passed != 1 || run.Total != 2 || run.CostUSD != 0.42 {
		t.Errorf("the run is %+v", run)
	}
	if len(run.Lanes) != 0 {
		t.Errorf("the list carried the lanes of a run: %+v", run.Lanes)
	}

	var one gateAnswer
	c.do(http.MethodGet, "/gate.json?run=abc1234-20260912T000000Z", nil, http.StatusOK, &one)
	if one.Run == nil || len(one.Run.Lanes) != 1 {
		t.Fatalf("the run read back is %+v", one.Run)
	}
	lane := one.Run.Lanes[0]
	if lane.Name != "reads/pick-one" || lane.Goal != "pick one of the two" ||
		lane.ModelCalls != 3 || lane.ToolCalls != 5 || lane.WallMs != 120000 {
		t.Errorf("the lane is %+v", lane)
	}
	if len(lane.Checks) != 2 || lane.Checks[1].Got != "a question" {
		t.Errorf("the lane's checks are %+v", lane.Checks)
	}

	var behind gateAnswer
	c.do(http.MethodGet,
		"/gate.json?run=abc1234-20260912T000000Z&condition=reads/pick-one",
		nil, http.StatusOK, &behind)
	if behind.Records == nil || behind.Records.Record.TaskID != "t-pick-one" {
		t.Fatalf("the record behind the check is %+v", behind.Records)
	}
	if len(behind.Records.Record.Steps) != 1 ||
		behind.Records.Record.Steps[0].Title != "read the two" {
		t.Errorf("the record's steps are %+v", behind.Records.Record.Steps)
	}
	c.do(http.MethodGet,
		"/gate.json?run=abc1234-20260912T000000Z&condition=../trials",
		nil, http.StatusBadRequest, nil)

	c.do(http.MethodGet, "/gate.json?run=nothing-here", nil, http.StatusBadRequest, nil)
	c.do(http.MethodGet, "/gate.json?run=../trials", nil, http.StatusBadRequest, nil)
}

func TestTheGatePageIsServedWithoutAToken(t *testing.T) {
	c := newClientIn(t, t.TempDir())
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gate.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /gate.html = %d", rec.Code)
	}
	if body := rec.Body.String(); len(body) < 1000 || body[:9] != "<!doctype" {
		t.Errorf("the page is %d bytes", len(body))
	}

	rec = httptest.NewRecorder()
	c.server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gate.json", nil))
	if rec.Code == http.StatusOK {
		t.Errorf("GET /gate.json answered %d with no token", rec.Code)
	}
}

func writeGateRecord(t *testing.T, data, run, file, condition string, record trial.Record) {
	t.Helper()
	dir := filepath.Join(data, trial.RunsSubdir, run, file, condition)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, condition+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
