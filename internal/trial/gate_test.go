package trial

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
)

func TestTheSummaryNamesEveryCheckAndCountsTheRun(t *testing.T) {
	booked := passing("book-the-room", "the room was booked", true)
	booked.Ledger = &LedgerReading{Passed: 1, Total: 1,
		Checks: []CheckResult{{Name: "one booking arrived", Passed: true}}}

	out := aRun(t, map[string][]Record{
		"testsite":                {booked},
		"reads/pick-one":          {passing("pick-one", "picked one", true)},
		"scheduling/at-6pm-today": {passing("at-6pm-today", "the moment is 6pm", false)},
	})
	gate, err := Summarise(GateOptions{Out: out, Commit: "head",
		Now: at("2026-09-11T04:00:00Z"), Stdout: &strings.Builder{}})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"testsite/book-the-room/the room was booked": true,
		"testsite/book-the-room/one booking arrived": true,
		"reads/pick-one/picked one":                  true,
		"scheduling/at-6pm-today/the moment is 6pm":  false,
	} {
		held, found := gate.Checks[name]
		if !found {
			t.Errorf("%q is not in the summary", name)
			continue
		}
		if held != want {
			t.Errorf("%q = %v, want %v", name, held, want)
		}
	}
	if gate.Conditions != 3 {
		t.Errorf("conditions = %d, want 3", gate.Conditions)
	}
	if len(gate.Checks) != 4 {
		t.Errorf("%d checks, want 4", len(gate.Checks))
	}

	if gate.CostUSD != 3 {
		t.Errorf("costUsd = %v, want 3", gate.CostUSD)
	}
	if gate.WallMs != 60000 {
		t.Errorf("wallMs = %d, want 60000", gate.WallMs)
	}
	if gate.Commit != "head" {
		t.Errorf("the summary does not say what it is of: %+v", gate)
	}
}

func TestARegressionIsNotWritten(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	before := Gate{Checks: map[string]bool{
		"reads/pick-one/picked one":                 true,
		"scheduling/at-6pm-today/the moment is 6pm": true,
	}}
	wroteGate(t, write, before)
	out := aRun(t, map[string][]Record{
		"reads":      {passing("pick-one", "picked one", false)},
		"scheduling": {passing("at-6pm-today", "the moment is 6pm", true)},
	})

	said := &strings.Builder{}
	_, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if err == nil {
		t.Fatal("a check that passed and now fails was allowed to land")
	}
	if !strings.Contains(err.Error(), "went backwards") {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(said.String(), "picked one (regression)") ||
		!strings.Contains(said.String(), "1 regressions") {
		t.Errorf("the table does not name the regression:\n%s", said)
	}
	if kept, _, _ := LoadGate(write); kept.Checks["reads/pick-one/picked one"] != true {
		t.Error("the summary was overwritten by the run that went backwards")
	}

	gate, err := Summarise(GateOptions{Out: out, Write: write, Known: []string{"reads/pick-one/picked one"},
		Now: at("2026-09-11T04:00:00Z"), Stdout: &strings.Builder{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(gate.Known) != 1 || gate.Known[0] != "reads/pick-one/picked one" {
		t.Errorf("known = %v", gate.Known)
	}
	landed, _, _ := LoadGate(write)
	if landed.Checks["reads/pick-one/picked one"] {
		t.Error("the known miss was written as a pass")
	}

	if _, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: &strings.Builder{}}); err != nil {
		t.Fatalf("the known miss was not carried forward: %v", err)
	}
}

func TestANewCheckIsRecordedAsItIs(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads": {passing("pick-one", "picked one", true),
			passing("kyoto-hostels", "three hostels", false)},
	})
	said := &strings.Builder{}
	gate, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if err != nil {
		t.Fatal(err)
	}
	if held, found := gate.Checks["reads/kyoto-hostels/three hostels"]; !found || held {
		t.Errorf("the new check is %v, %v", held, found)
	}
	if !strings.Contains(said.String(), "three hostels") ||
		!strings.Contains(said.String(), "FAIL") {
		t.Errorf("the table does not show the new check arriving:\n%s", said)
	}
	if !strings.Contains(said.String(), "0 regressions") {
		t.Errorf("a new failing check was called a regression:\n%s", said)
	}
}

func TestALaneTheMockAnsweredNeverRatchetsTheBaseline(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{"reads/pick-one/picked one": false}})
	mocked := passing("pick-one", "picked one", true)
	mocked.Server = Status{Provider: model.ProviderMock, Label: "mock"}
	out := aRun(t, map[string][]Record{
		"reads":    {mocked},
		"testsite": {signedIn(passing("book-the-room", "the room was booked", true))},
	})

	said := &strings.Builder{}
	_, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if err == nil {
		t.Fatal("a run the mock answered was allowed to land")
	}
	if !errors.Is(err, ErrGateMock) {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(said.String(), "mock lane: reads/pick-one") {
		t.Errorf("the mock lane is not named:\n%s", said)
	}
	if strings.Contains(said.String(), "mock lane: testsite") {
		t.Errorf("the lane that ran on a model was called a mock lane:\n%s", said)
	}
	if kept, _, _ := LoadGate(write); kept.Checks["reads/pick-one/picked one"] {
		t.Error("the summary was overwritten by the run the mock answered")
	}

	if _, err := Summarise(GateOptions{Out: out, Write: write, Mock: true, Now: at("2026-09-11T04:00:00Z"), Stdout: &strings.Builder{}}); err != nil {
		t.Fatalf("--mock: %v", err)
	}
	landed, found, _ := LoadGate(write)
	if !found || !landed.Checks["reads/pick-one/picked one"] {
		t.Error("the run allowed by --mock was not written")
	}
}

func aRun(t *testing.T, lanes map[string][]Record) string {
	t.Helper()
	out := t.TempDir()
	for lane, records := range lanes {
		dir := filepath.Join(out, lane)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, record := range records {
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, Slug(record.Name)+itoa(i)+".json")
			if err := os.WriteFile(name, raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

func passing(name, check string, held bool) Record {
	return Record{
		Name: name, TaskID: "t-" + name, Status: StatusClosed,
		StartedAt: "2026-09-11T03:00:00Z", FinishedAt: "2026-09-11T03:01:00Z",
		Road:  &RoadReading{Passed: 0, Total: 1, Checks: []RoadResult{{Name: check, Passed: held}}},
		Usage: Total{CostUSD: 1},
	}
}

func signedIn(record Record) Record {
	record.Server = Status{Provider: model.ProviderCodexOAuth,
		Label: model.CodexOAuthLabel, SignedIn: true}
	return record
}

func wroteGate(t *testing.T, path string, gate Gate) {
	t.Helper()
	raw, err := json.MarshalIndent(gate, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func at(stamp string) time.Time {
	moment, _ := time.Parse(time.RFC3339, stamp)
	return moment
}

func TestAFlipTheRerunHoldsIsNotARegression(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads":       {passing("pick-one", "picked one", false)},
		"rerun/reads": {passing("pick-one", "picked one", true)},
	})

	said := &strings.Builder{}
	gate, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if err != nil {
		t.Fatalf("a flip the rerun held was called a regression: %v", err)
	}
	if !gate.Checks["reads/pick-one/picked one"] {
		t.Error("the rerun's reading is not the one recorded")
	}
	if !strings.Contains(said.String(), "picked one (held on rerun)") {
		t.Errorf("the table does not mark the held flip:\n%s", said)
	}
	if !strings.Contains(said.String(), "1 flipped · 1 held on rerun · 0 regressions") {
		t.Errorf("the totals do not count the rerun:\n%s", said)
	}

	if gate.CostUSD != 2 {
		t.Errorf("costUsd = %v, want 2", gate.CostUSD)
	}
	if landed, found, _ := LoadGate(write); !found || !landed.Checks["reads/pick-one/picked one"] {
		t.Error("the run the rerun rescued was not written")
	}
}

func TestAFlipThatFailsAgainIsTheRegression(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads":       {passing("pick-one", "picked one", false)},
		"rerun/reads": {passing("pick-one", "picked one", false)},
	})

	said := &strings.Builder{}
	_, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if !errors.Is(err, ErrGateRatchet) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(said.String(), "picked one (regression)") ||
		!strings.Contains(said.String(), "1 flipped · 0 held on rerun · 1 regressions") {
		t.Errorf("the table does not name the confirmed flip:\n%s", said)
	}
	if kept, _, _ := LoadGate(write); !kept.Checks["reads/pick-one/picked one"] {
		t.Error("the summary was overwritten by the flip that failed again")
	}
}

func TestARerunDecidesOnlyWhatFlipped(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{
		"reads/pick-one/picked one":  true,
		"reads/pick-one/one arrived": true,
	}})
	out := aRun(t, map[string][]Record{
		"reads":       {withLedger(passing("pick-one", "picked one", false), "one arrived", true)},
		"rerun/reads": {withLedger(passing("pick-one", "picked one", true), "one arrived", false)},
	})

	said := &strings.Builder{}
	gate, err := Summarise(GateOptions{Out: out, Write: write, Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	if err != nil {
		t.Fatalf("a rerun's own flip was called a regression: %v", err)
	}
	if !gate.Checks["reads/pick-one/one arrived"] {
		t.Error("the rerun overwrote a check that did not flip")
	}
	if !strings.Contains(said.String(), "one arrived (failed on rerun)") {
		t.Errorf("the rerun's own flip is not printed:\n%s", said)
	}
	if !strings.Contains(said.String(), "1 flipped · 1 held on rerun · 0 regressions") {
		t.Errorf("the totals count the rerun's own flip:\n%s", said)
	}
}

func TestFlippedNamesTheConditionsToRunAgain(t *testing.T) {
	dir := t.TempDir()
	write := filepath.Join(dir, "gate.json")
	wroteGate(t, write, Gate{Checks: map[string]bool{
		"reads/pick-one/picked one":                  true,
		"reads/pick-one/one arrived":                 true,
		"scheduling/at-6pm-today/the moment is 6pm":  true,
		"testsite/book-the-room/the room was booked": true,
	}})
	out := aRun(t, map[string][]Record{
		"reads": {withLedger(passing("pick-one", "picked one", false), "one arrived", false)},

		"scheduling": {passing("at-6pm-today", "the moment is 6pm", true)},
		"testsite":   {passing("book-the-room", "the room was booked", false)},
	})

	said := &strings.Builder{}
	if _, err := Summarise(GateOptions{Out: out, Write: write, Flipped: true, Known: []string{"testsite/book-the-room/the room was booked"},
		Now: at("2026-09-11T04:00:00Z"), Stdout: said}); err != nil {
		t.Fatal(err)
	}
	if said.String() != "reads/pick-one\n" {
		t.Errorf("--flipped said %q", said)
	}
	kept, _, _ := LoadGate(write)
	if len(kept.Checks) != 4 || len(kept.Known) != 0 {
		t.Errorf("--flipped wrote to the summary: %+v", kept)
	}
}

func withLedger(record Record, check string, held bool) Record {
	record.Ledger = &LedgerReading{Passed: 1, Total: 1,
		Checks: []CheckResult{{Name: check, Passed: held}}}
	return record
}
