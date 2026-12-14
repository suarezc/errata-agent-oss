package trial

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/model"
)

const RunsSubdir = "trial-gate"

type GateCheck struct {
	Name string `json:"name"`

	Side   string `json:"side"`
	Want   string `json:"want,omitempty"`
	Got    string `json:"got,omitempty"`
	Passed bool   `json:"passed"`

	Rerun *bool `json:"rerun,omitempty"`
}

type GateLane struct {
	Name      string `json:"name"`
	File      string `json:"file"`
	Condition string `json:"condition"`
	Goal      string `json:"goal,omitempty"`
	TaskID    string `json:"taskId,omitempty"`
	Status    string `json:"status,omitempty"`

	Provider  string `json:"provider,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
	WallMs    int64  `json:"wallMs"`

	FirstToldMs  *int64  `json:"firstToldMs,omitempty"`
	CostUSD      float64 `json:"costUsd"`
	ModelCalls   int     `json:"modelCalls"`
	ToolCalls    int     `json:"toolCalls"`
	Steps        int     `json:"steps"`
	InputTokens  int     `json:"inputTokens"`
	CachedTokens int     `json:"cachedTokens"`
	OutputTokens int     `json:"outputTokens"`

	Stall *Stall `json:"stall,omitempty"`

	Answer string `json:"answer,omitempty"`
	Passed int    `json:"passed"`
	Total  int    `json:"total"`

	Rerun  bool        `json:"rerun"`
	Checks []GateCheck `json:"checks,omitempty"`
}

type GateRun struct {
	Name       string  `json:"name"`
	Commit     string  `json:"commit,omitempty"`
	At         string  `json:"at,omitempty"`
	CostUSD    float64 `json:"costUsd"`
	WallMs     int64   `json:"wallMs"`
	Conditions int     `json:"conditions"`
	Passed     int     `json:"passed"`
	Total      int     `json:"total"`

	RerunAt     string `json:"rerunAt,omitempty"`
	RerunWallMs int64  `json:"rerunWallMs,omitempty"`

	Reruns []string `json:"reruns"`
	Mocked []string `json:"mocked"`

	Lanes []GateLane `json:"lanes,omitempty"`
}

func GateRuns(root string) ([]GateRun, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []GateRun{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]GateRun, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		run, err := readRunDir(filepath.Join(root, entry.Name()), entry.Name(), false)
		if err != nil {

			continue
		}
		out = append(out, run)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func LoadGateRun(root, name string) (GateRun, error) {
	dir, err := runDir(root, name)
	if err != nil {
		return GateRun{}, err
	}
	return readRunDir(dir, name, true)
}

func readRunDir(dir, name string, detail bool) (GateRun, error) {
	run := GateRun{Name: name, Commit: commitOf(name), Reruns: []string{}, Mocked: []string{}}
	dirs, err := laneDirs(dir)
	if err != nil {
		return run, err
	}
	firstDirs, rerunDirs := splitPasses(dirs)
	first, err := readLanes(dir, firstDirs)
	if err != nil {
		return run, err
	}
	if len(first) == 0 {
		return run, fmt.Errorf("%s holds no trial records", dir)
	}
	rerun, err := readLanes(filepath.Join(dir, GateRerunDir), rerunDirs)
	if err != nil {
		return run, err
	}
	again := map[string]GateLane{}
	for _, lane := range rerun {
		again[lane.Name] = lane
	}

	var start, end, rerunStart, rerunEnd time.Time
	for i := range first {
		lane := &first[i]
		if second, ran := again[lane.Name]; ran {
			lane.Rerun = true
			run.Reruns = append(run.Reruns, lane.Name)
			markRerun(lane, second)
		}
		run.Conditions++
		run.Passed += lane.Passed
		run.Total += lane.Total
		run.CostUSD += lane.CostUSD
		if lane.Provider == model.ProviderMock {
			run.Mocked = append(run.Mocked, lane.Name)
		}
		start, end = widenLane(start, end, *lane)
	}

	for _, lane := range rerun {
		run.CostUSD += lane.CostUSD
		rerunStart, rerunEnd = widenLane(rerunStart, rerunEnd, lane)
	}
	run.CostUSD = roundUSD(run.CostUSD)
	if !start.IsZero() {
		run.At = start.Format(time.RFC3339)
		if end.After(start) {
			run.WallMs = end.Sub(start).Milliseconds()
		}
	}
	if !rerunStart.IsZero() {
		run.RerunAt = rerunStart.Format(time.RFC3339)
		if rerunEnd.After(rerunStart) {
			run.RerunWallMs = rerunEnd.Sub(rerunStart).Milliseconds()
		}
	}
	sort.Strings(run.Reruns)
	sort.Strings(run.Mocked)
	if detail {
		run.Lanes = first
	}
	return run, nil
}

func readLanes(root string, dirs []string) ([]GateLane, error) {
	out := []GateLane{}
	for _, dir := range dirs {
		records, err := LoadRecords(filepath.Join(root, dir))
		if err != nil {
			return nil, err
		}
		file := dir
		if at := strings.Index(dir, string(filepath.Separator)); at >= 0 {
			file = dir[:at]
		}
		for _, record := range records {
			out = append(out, lane(file, record))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func lane(file string, record Record) GateLane {
	out := GateLane{
		Name: file + "/" + record.Name, File: file, Condition: record.Name,
		Goal: record.Goal, TaskID: record.TaskID, Status: record.Status,
		Provider: record.Server.Provider, StartedAt: record.StartedAt,
		WallMs: wallOf(record), FirstToldMs: record.Usage.FirstToldMs,
		CostUSD: roundUSD(record.Usage.CostUSD), ModelCalls: record.Usage.ModelCalls,
		ToolCalls: record.Usage.ToolCalls, Steps: len(record.Steps),
		InputTokens: record.Usage.InputTokens, CachedTokens: record.Usage.CachedTokens,
		OutputTokens: record.Usage.OutputTokens,
		Stall:        record.Stall, Checks: []GateCheck{},
	}
	if record.Answer != nil {
		out.Answer = record.Answer.Body
	}

	at := map[string]int{}
	add := func(check GateCheck) {
		if i, already := at[check.Name]; already {
			out.Checks[i].Passed = out.Checks[i].Passed && check.Passed
			if !check.Passed {
				out.Checks[i].Want, out.Checks[i].Got = check.Want, check.Got
			}
			return
		}
		at[check.Name] = len(out.Checks)
		out.Checks = append(out.Checks, check)
	}
	if record.Road != nil {
		for _, check := range record.Road.Checks {
			add(GateCheck{Name: check.Name, Side: "record",
				Want: check.Want, Got: check.Got, Passed: check.Passed})
		}
	}
	if record.Ledger != nil {
		for _, check := range record.Ledger.Checks {
			want := check.Want
			if want == "" {
				want = check.Path
			}
			add(GateCheck{Name: check.Name, Side: "ledger",
				Want: want, Got: check.Got, Passed: check.Passed})
		}
	}
	for _, check := range out.Checks {
		out.Total++
		if check.Passed {
			out.Passed++
		}
	}
	return out
}

func markRerun(lane *GateLane, second GateLane) {
	held := map[string]bool{}
	for _, check := range second.Checks {
		held[check.Name] = check.Passed
	}
	for i, check := range lane.Checks {
		if passed, ran := held[check.Name]; ran {
			lane.Checks[i].Rerun = &passed
		}
	}
}

func wallOf(record Record) int64 {
	if record.WallMs > 0 {
		return record.WallMs
	}
	started, err := time.Parse(time.RFC3339, record.StartedAt)
	if err != nil {
		return 0
	}
	finished, err := time.Parse(time.RFC3339, record.FinishedAt)
	if err != nil || !finished.After(started) {
		return 0
	}
	return finished.Sub(started).Milliseconds()
}

func widenLane(first, last time.Time, lane GateLane) (time.Time, time.Time) {
	at, err := time.Parse(time.RFC3339, lane.StartedAt)
	if err != nil {
		return first, last
	}
	if first.IsZero() || at.Before(first) {
		first = at
	}
	end := at.Add(time.Duration(lane.WallMs) * time.Millisecond)
	if end.After(last) {
		last = end
	}
	return first, last
}

func commitOf(name string) string {
	if at := strings.LastIndex(name, "-"); at > 0 {
		return name[:at]
	}
	return name
}

type GateRecords struct {
	Condition string  `json:"condition"`
	Record    Record  `json:"record"`
	Rerun     *Record `json:"rerun,omitempty"`
}

func LoadGateRecords(root, run, condition string) (GateRecords, error) {
	out := GateRecords{Condition: condition}
	if _, err := runDir(root, run); err != nil {
		return out, err
	}
	file, name, found := strings.Cut(condition, "/")
	if !found || !plainElement(file) || !plainElement(name) {
		return out, fmt.Errorf("%q is not the name of a condition", condition)
	}
	dir := filepath.Join(root, run)
	record, ok, err := findRecord(dir, file, name)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, fmt.Errorf("%s has no record of %s", run, condition)
	}
	out.Record = record
	if second, ok, err := findRecord(filepath.Join(dir, GateRerunDir), file, name); err == nil && ok {
		out.Rerun = &second
	}
	return out, nil
}

func findRecord(pass, file, name string) (Record, bool, error) {
	dirs, err := laneDirs(pass)
	if err != nil {
		return Record{}, false, err
	}
	for _, dir := range dirs {
		if dir != file && !strings.HasPrefix(dir, file+string(filepath.Separator)) {
			continue
		}
		records, err := LoadRecords(filepath.Join(pass, dir))
		if err != nil {
			return Record{}, false, err
		}
		for _, record := range records {
			if record.Name == name {
				return record, true, nil
			}
		}
	}
	return Record{}, false, nil
}

func runDir(root, run string) (string, error) {
	if !plainElement(run) {
		return "", fmt.Errorf("%q is not the name of a run", run)
	}
	return filepath.Join(root, run), nil
}

func plainElement(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}
