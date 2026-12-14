package trial

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/store"
)

func infra(record Record, why string) Record {
	record.Infra = []string{why}
	return record
}

func summarise(t *testing.T, out, write string, rebaseline bool) (string, error) {
	t.Helper()
	said := &strings.Builder{}
	_, err := Summarise(GateOptions{Out: out, Write: write, Rebaseline: rebaseline,
		Now: at("2026-09-11T04:00:00Z"), Stdout: said})
	return said.String(), err
}

func TestALaneThatFailedOutsideTheAgentIsRunAgainAndNeverPinned(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1,
		Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads": {infra(passing("pick-one", "picked one", false),
			"a model call failed: I could not get that far: Rate limit exceeded")},
	})

	flipped := &strings.Builder{}
	if _, err := Summarise(GateOptions{Out: out, Write: write, Flipped: true,
		Stdout: flipped}); err != nil || flipped.String() != "reads/pick-one\n" {
		t.Fatalf("--flipped said %q, err %v", flipped, err)
	}
	said, err := summarise(t, out, write, true)
	if !errors.Is(err, ErrGateInfra) || !strings.Contains(said, "Rate limit exceeded") {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	if kept, _, _ := LoadGate(write); !kept.Checks["reads/pick-one/picked one"] {
		t.Errorf("the pin was written: %+v", kept)
	}
}

func TestAnInfraLaneTheRerunReadsCleanlyIsRead(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1,
		Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads":       {infra(passing("pick-one", "picked one", false), "the owner could not be asked")},
		"rerun/reads": {passing("pick-one", "picked one", true)},
	})

	if said, err := summarise(t, out, write, false); err != nil {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	if kept, _, _ := LoadGate(write); !kept.Checks["reads/pick-one/picked one"] {
		t.Errorf("pin = %+v", kept)
	}
}

func TestACheckThePinHoldsThatTheRunDidNotReadIsARegression(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1, Checks: map[string]bool{
		"reads/pick-one/picked one": true, "reads/pick-one/one arrived": true}})
	out := aRun(t, map[string][]Record{"reads": {passing("pick-one", "picked one", true)}})

	flipped := &strings.Builder{}
	if _, err := Summarise(GateOptions{Out: out, Write: write, Flipped: true,
		Stdout: flipped}); err != nil || flipped.String() != "reads/pick-one\n" {
		t.Fatalf("--flipped said %q, err %v", flipped, err)
	}
	said, err := summarise(t, out, write, false)
	if !errors.Is(err, ErrGateRatchet) || !strings.Contains(said, "one arrived (unread)") {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
}

func TestARunWithFewerConditionsThanThePinIsRefused(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 2, Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{"reads": {passing("pick-one", "picked one", true)}})

	if _, err := summarise(t, out, write, false); !errors.Is(err, ErrGateShort) {
		t.Fatalf("err = %v", err)
	}
}

func TestARunOfAnotherHarnessIsComparedOnlyByARebaseline(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1, Harness: "aaaa",
		Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{"reads": {passing("pick-one", "picked one", false)}})
	if err := os.WriteFile(filepath.Join(out, GateHarnessFile), []byte("bbbb\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := summarise(t, out, write, false); !errors.Is(err, ErrGateHarness) {
		t.Fatalf("err = %v", err)
	}
	if kept, _, _ := LoadGate(write); kept.Harness != "aaaa" {
		t.Fatalf("the pin was written: %+v", kept)
	}
	if said, err := summarise(t, out, write, true); err != nil {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	kept, _, _ := LoadGate(write)
	if kept.Harness != "bbbb" || kept.Checks["reads/pick-one/picked one"] {
		t.Errorf("rebaseline wrote %+v", kept)
	}
}

func TestALaneWithNoFirstRecordIsReadFromItsRerun(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 2, Checks: map[string]bool{
		"reads/pick-one/picked one": true, "reads/kyoto-hostels/three hostels": true}})
	out := aRun(t, map[string][]Record{"reads": {passing("pick-one", "picked one", true)}})

	flipped := &strings.Builder{}
	if _, err := Summarise(GateOptions{Out: out, Write: write, Flipped: true,
		Stdout: flipped}); err != nil || flipped.String() != "reads/kyoto-hostels\n" {
		t.Fatalf("--flipped said %q, err %v", flipped, err)
	}
	rerun := filepath.Join(out, GateRerunDir, "reads")
	if err := os.MkdirAll(rerun, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, rerun, passing("kyoto-hostels", "three hostels", true))
	if said, err := summarise(t, out, write, false); err != nil {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	if kept, _, _ := LoadGate(write); kept.Conditions != 2 || !kept.Checks["reads/kyoto-hostels/three hostels"] {
		t.Errorf("pin = %+v", kept)
	}
}

func TestAFlipWhoseRerunFailedOutsideTheAgentIsNotARegression(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1,
		Checks: map[string]bool{"reads/pick-one/picked one": true}})
	out := aRun(t, map[string][]Record{
		"reads":       {passing("pick-one", "picked one", false)},
		"rerun/reads": {infra(passing("pick-one", "picked one", false), "the owner could not be asked")},
	})

	if said, err := summarise(t, out, write, false); !errors.Is(err, ErrGateInfra) {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
}

func TestACleanRecordOfAConditionSupersedesItsInfraRecord(t *testing.T) {
	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 1,
		Checks: map[string]bool{"race/word-mid-turn/the word landed": true}})
	out := aRun(t, map[string][]Record{"race": {
		infra(passing("word-mid-turn", "the word landed", false), "the race did not take"),
		passing("word-mid-turn", "the word landed", true),
	}})

	if said, err := summarise(t, out, write, false); err != nil {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	if kept, _, _ := LoadGate(write); kept.Conditions != 1 {
		t.Errorf("the two records of one condition were counted as %d", kept.Conditions)
	}
}

func writeRecord(t *testing.T, dir string, record Record) {
	t.Helper()
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, Slug(record.Name)+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedModelCallLeavesARecordTheGateDoesNotRead(t *testing.T) {
	fake := newAgent(t)
	fake.thread.Events = []store.Event{hand("ok", 100)}
	fake.says = []string{core.CallFailedSay + "Rate limit exceeded"}
	out := t.TempDir()
	at := &clock{at: time.Date(2026, 9, 24, 9, 0, 0, 0, time.UTC), step: 30 * time.Second}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: filepath.Join(out, "reads"), Root: t.TempDir(),
		Poll: time.Millisecond, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{
		{Name: "rate-limited", Goal: "Pick one.", Record: &RecordCheck{Checks: []RoadCheck{
			{Name: "it said so", Says: "could not get that far"}}}},
		{Name: "no-source", Goal: "Read this.", Sources: []Source{{Title: "gone", File: "gone.md"}}},
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(records[0].Infra) != 1 || !strings.Contains(records[0].Infra[0], "Rate limit exceeded") {
		t.Fatalf("infra = %q", records[0].Infra)
	}
	if passed, total := records[0].RoadChecks(); passed != 1 || total != 1 {
		t.Fatalf("the check was not read on the record: %d/%d", passed, total)
	}

	write := filepath.Join(t.TempDir(), "gate.json")
	wroteGate(t, write, Gate{Conditions: 2})
	flipped := &strings.Builder{}
	if _, err := Summarise(GateOptions{Out: out, Write: write, Flipped: true,
		Stdout: flipped}); err != nil || flipped.String() != "reads/no-source\nreads/rate-limited\n" {
		t.Fatalf("--flipped said %q, err %v", flipped, err)
	}
	said := &strings.Builder{}
	gate, err := Summarise(GateOptions{Out: out, Write: write, Stdout: said})
	if !errors.Is(err, ErrGateInfra) {
		t.Fatalf("err = %v, said:\n%s", err, said)
	}
	if len(gate.Checks) != 0 {
		t.Errorf("the gate read checks off an infra record: %v", gate.Checks)
	}
}
