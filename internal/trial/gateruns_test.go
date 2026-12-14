package trial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheRunsAreListedNewestFirstWithWhatTheyCost(t *testing.T) {
	root := t.TempDir()
	writeRun(t, root, "aaaaaaa-20260911T000000Z", map[string][]Record{
		"reads": {signedIn(passing("pick-one", "picked one", true))},
	})
	writeRun(t, root, "bbbbbbb-20260912T000000Z", map[string][]Record{
		"reads":       {signedIn(passing("pick-one", "picked one", false))},
		"correction":  {signedIn(withLedger(passing("same-ask", "both moments", true), "got the second", true))},
		"rerun/reads": {signedIn(passing("pick-one", "picked one", true))},
	})

	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	runs, err := GateRuns(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("the runs are %+v", runs)
	}
	if runs[0].Name != "bbbbbbb-20260912T000000Z" || runs[1].Name != "aaaaaaa-20260911T000000Z" {
		t.Errorf("the newest run is not first: %s then %s", runs[0].Name, runs[1].Name)
	}
	newest := runs[0]
	if newest.Commit != "bbbbbbb" {
		t.Errorf("the commit off the run's name is %q", newest.Commit)
	}

	if newest.Conditions != 2 || newest.Total != 3 || newest.Passed != 2 {
		t.Errorf("the run is %d conditions and %d/%d checks",
			newest.Conditions, newest.Passed, newest.Total)
	}
	if newest.CostUSD != 3 {
		t.Errorf("the run cost %v, and the rerun's lane is part of it", newest.CostUSD)
	}
	if len(newest.Reruns) != 1 || newest.Reruns[0] != "reads/pick-one" {
		t.Errorf("the reruns are %v", newest.Reruns)
	}

	if newest.RerunAt == "" {
		t.Errorf("the rerun's own start is %q", newest.RerunAt)
	}
	if newest.At == "" || newest.WallMs == 0 {
		t.Errorf("the run says it started at %q and took %dms", newest.At, newest.WallMs)
	}

	if newest.Lanes != nil {
		t.Errorf("the list carried %d lanes", len(newest.Lanes))
	}
}

func TestARunReadsBackEveryCheckWithWhatTheRerunSaid(t *testing.T) {
	root := t.TempDir()
	writeRun(t, root, "ccccccc-20260912T000000Z", map[string][]Record{
		"reads":       {signedIn(withLedger(passing("pick-one", "picked one", false), "asked once", true))},
		"correction":  {signedIn(passing("same-ask", "both moments", true))},
		"rerun/reads": {signedIn(passing("pick-one", "picked one", true))},
	})

	run, err := LoadGateRun(root, "ccccccc-20260912T000000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Lanes) != 2 {
		t.Fatalf("the run's lanes are %+v", run.Lanes)
	}
	lane := run.Lanes[1]
	if lane.Name != "reads/pick-one" {
		lane = run.Lanes[0]
	}
	if !lane.Rerun {
		t.Errorf("%s was rerun and does not say so", lane.Name)
	}
	if lane.Provider == "" || lane.CostUSD != 1 || lane.WallMs == 0 {
		t.Errorf("the lane is %+v", lane)
	}

	sides := map[string]string{}
	for _, check := range lane.Checks {
		sides[check.Name] = check.Side
	}
	if sides["picked one"] != "record" || sides["asked once"] != "ledger" {
		t.Errorf("the checks came from %v", sides)
	}
	for _, check := range lane.Checks {
		switch check.Name {
		case "picked one":
			if check.Passed {
				t.Errorf("the first pass failed %q and the run says it held", check.Name)
			}
			if check.Rerun == nil || !*check.Rerun {
				t.Errorf("the rerun held %q and the check does not say so", check.Name)
			}
		case "asked once":
			if check.Rerun != nil {
				t.Errorf("%q did not flip and carries a rerun", check.Name)
			}
		}
	}
}

func TestARunNameNeverReachesOutOfTheRunsDirectory(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"", ".", "..", "../trials", "a/b"} {
		if _, err := LoadGateRun(root, name); err == nil {
			t.Errorf("%q was read as a run", name)
		} else if !strings.Contains(err.Error(), "not the name of a run") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestOneConditionsRecordIsReadBackWhole(t *testing.T) {
	root := t.TempDir()
	first := signedIn(passing("pick-one", "picked one", false))
	first.Goal = "pick one of the two"
	first.Steps = []Step{{ID: "s1", Kind: "reader", Title: "read the two", Status: "done"}}
	writeRun(t, root, "ddddddd-20260912T000000Z", map[string][]Record{
		"reads":       {first},
		"rerun/reads": {signedIn(passing("pick-one", "picked one", true))},
	})

	records, err := LoadGateRecords(root, "ddddddd-20260912T000000Z", "reads/pick-one")
	if err != nil {
		t.Fatal(err)
	}
	if records.Record.Goal != "pick one of the two" || len(records.Record.Steps) != 1 {
		t.Errorf("the record is %+v", records.Record)
	}
	if records.Rerun == nil || records.Rerun.Name != "pick-one" {
		t.Errorf("the rerun beside it is %+v", records.Rerun)
	}

	if _, err := LoadGateRecords(root, "ddddddd-20260912T000000Z", "reads/nothing"); err == nil {
		t.Error("a condition with no record was read")
	}
	for _, name := range []string{"reads", "../trials/x", "reads/../../etc", `reads\x`} {
		if _, err := LoadGateRecords(root, "ddddddd-20260912T000000Z", name); err == nil {
			t.Errorf("%q was read as a condition", name)
		}
	}
}

func writeRun(t *testing.T, root, name string, lanes map[string][]Record) {
	t.Helper()
	for lane, records := range lanes {
		dir := filepath.Join(root, name, filepath.FromSlash(lane))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, record := range records {
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, Slug(record.Name)+itoa(i)+".json")
			if err := os.WriteFile(file, raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
