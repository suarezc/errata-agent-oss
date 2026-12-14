package trial

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"errata-agent/internal/model"
)

const (
	GateFile = "trials/gate.json"

	GateBaselinePending = "pending"

	GateRerunDir = "rerun"

	// GateHarnessFile, in a run's output directory, holds the fingerprint of
	// the harness the run was made with.
	GateHarnessFile = "harness"
)

var ErrGateMock = errors.New("the gate ran on the mock")

var ErrGateRatchet = errors.New("the prompt gate went backwards")

var ErrGateInfra = errors.New("the run failed outside the agent")

var ErrGateHarness = errors.New("the harness changed since the pin")

var ErrGateShort = errors.New("the run read fewer conditions than the pin")

type Gate struct {
	Commit     string  `json:"commit"`
	At         string  `json:"at,omitempty"`
	CostUSD    float64 `json:"costUsd"`
	WallMs     int64   `json:"wallMs"`
	Conditions int     `json:"conditions"`

	Checks map[string]bool `json:"checks"`

	Known []string `json:"known"`

	Baseline string `json:"baseline,omitempty"`

	// Harness is the fingerprint of the harness the pin was made with. A run
	// is compared only with a pin of the same fingerprint.
	Harness string `json:"harness,omitempty"`
}

func LoadGate(path string) (Gate, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Gate{}, false, nil
	}
	if err != nil {
		return Gate{}, false, err
	}
	var gate Gate
	if err := json.Unmarshal(raw, &gate); err != nil {
		return Gate{}, false, fmt.Errorf("%s is not a gate summary: %w", path, err)
	}
	return gate, true, nil
}

type GateOptions struct {
	Out string

	Write string

	Known []string

	Flipped bool

	// With Rebaseline the run is written as the pin without being compared
	// with the old one. A condition with no clean record still refuses it.
	Rebaseline bool

	Commit string

	Mock   bool
	Now    time.Time
	Stdout io.Writer
}

func Summarise(opts GateOptions) (Gate, error) {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	gate, read, err := readRun(opts)
	if err != nil {
		return gate, err
	}
	previous, had, err := LoadGate(opts.Write)
	if opts.Write != "" && err != nil {
		return gate, err
	}
	gate.Known = mergeKnown(previous.Known, opts.Known)
	known := map[string]bool{}
	for _, name := range gate.Known {
		known[name] = true
	}
	flipped := flips(previous.Checks, read.first.checks, known)

	if opts.Flipped {
		again := map[string]bool{}
		for _, condition := range conditionsOf(flipped) {
			again[condition] = true
		}
		for condition := range read.infra {
			again[condition] = true
		}
		for _, condition := range sortedNames(again) {
			fmt.Fprintln(opts.Stdout, condition)
		}
		return gate, nil
	}
	for _, lane := range read.mocked {
		fmt.Fprintf(opts.Stdout, "mock lane: %s\n", lane)
	}
	if len(read.mocked) > 0 && !opts.Mock {
		return gate, fmt.Errorf("%w: %d lane(s) were answered by the %s provider; "+
			"%s is unchanged — build the base with a sign-in (`errata-agent trial base "+
			"--sign-in-from`), or pass --mock",
			ErrGateMock, len(read.mocked), model.ProviderMock, opts.Write)
	}

	marks, held := map[string]string{}, 0
	regressions := 0
	for _, name := range sortedNames(flipped) {
		condition, _ := split(name)
		if read.rerun.conditions[condition] && read.rerun.checks[name] {
			gate.Checks[name] = true
			marks[name] = markHeld
			held++
			continue
		}
		marks[name] = markRegression
		if _, again := read.rerun.checks[name]; !again {
			if _, once := read.first.checks[name]; !once {
				marks[name] = markUnread
			}
		}
		regressions++
	}
	for _, name := range sortedNames(read.rerun.checks) {
		if marks[name] != "" || read.rerun.checks[name] || !read.first.checks[name] {
			continue
		}
		marks[name] = markFresh
	}

	changed := compare(previous.Checks, gate.Checks, marks)
	fmt.Fprint(opts.Stdout, gateTable(changed))
	fmt.Fprint(opts.Stdout, gateTotals(gate, had, len(changed), len(flipped), held, regressions))
	for _, condition := range sortedNames(conditionSet(read.infra)) {
		fmt.Fprintf(opts.Stdout, "infra: %s: %s\n", condition,
			strings.Join(read.infra[condition], "; "))
	}
	if len(read.infra) > 0 {
		return gate, fmt.Errorf("%w: %d condition(s) failed outside the agent and have no "+
			"clean record on the rerun; %s is unchanged", ErrGateInfra, len(read.infra), opts.Write)
	}
	if opts.Rebaseline {
		fmt.Fprintf(opts.Stdout, "rebaseline: harness %s, %d conditions, written as the pin "+
			"without holding it to the old one\n", orNone(gate.Harness), gate.Conditions)
		if opts.Write == "" {
			return gate, nil
		}
		return gate, writeGate(opts.Write, gate)
	}
	if had && previous.Harness != gate.Harness {
		return gate, fmt.Errorf("%w (pin %s, run %s): the two cannot be compared; run the "+
			"gate again with GATE_REBASELINE=1 to pin this harness; %s is unchanged",
			ErrGateHarness, orNone(previous.Harness), orNone(gate.Harness), opts.Write)
	}
	if had && gate.Conditions < previous.Conditions {
		return gate, fmt.Errorf("%w: %d read, %d pinned; %s is unchanged",
			ErrGateShort, gate.Conditions, previous.Conditions, opts.Write)
	}
	if regressions > 0 {
		return gate, fmt.Errorf("%w: %d check(s) that passed do not now, and did not come "+
			"back on their rerun; %s is unchanged", ErrGateRatchet, regressions, opts.Write)
	}
	if opts.Write == "" {
		return gate, nil
	}
	return gate, writeGate(opts.Write, gate)
}

type run struct {
	first, rerun pass
	mocked       []string

	// infra holds the conditions that failed outside the agent and have no
	// clean record on either pass.
	infra map[string][]string
}

type pass struct {
	checks      map[string]bool
	conditions  map[string]bool
	costUSD     float64
	first, last time.Time
	mocked      []string

	infra map[string][]string
}

func readRun(opts GateOptions) (Gate, run, error) {
	gate := Gate{
		Commit: opts.Commit,
		At:     opts.Now.Format(time.RFC3339), Checks: map[string]bool{}, Known: []string{},
	}
	var read run
	dirs, err := laneDirs(opts.Out)
	if err != nil {
		return gate, read, err
	}
	firstDirs, rerunDirs := splitPasses(dirs)
	if read.first, err = readPass(opts.Out, firstDirs); err != nil {
		return gate, read, err
	}
	if read.rerun, err = readPass(filepath.Join(opts.Out, GateRerunDir), rerunDirs); err != nil {
		return gate, read, err
	}
	if len(read.first.conditions) == 0 {
		return gate, read, fmt.Errorf("%s holds no trial records", opts.Out)
	}
	for condition := range read.rerun.conditions {
		if !read.first.conditions[condition] {
			read.first.conditions[condition] = true
			read.first.infra[condition] = []string{"the first pass wrote no record"}
		}
	}

	read.infra = map[string][]string{}
	for condition, why := range read.first.infra {
		if !read.rerun.conditions[condition] {
			read.infra[condition] = why
			continue
		}
		if again := read.rerun.infra[condition]; len(again) > 0 {
			read.infra[condition] = again
			continue
		}
		for name, held := range read.rerun.checks {
			if strings.HasPrefix(name, condition+"/") {
				read.first.checks[name] = held
			}
		}
	}
	// A flip whose rerun failed outside the agent was not read again.
	for condition, why := range read.rerun.infra {
		if _, first := read.first.infra[condition]; !first {
			read.infra[condition] = why
		}
	}
	if raw, err := os.ReadFile(filepath.Join(opts.Out, GateHarnessFile)); err == nil {
		gate.Harness = strings.TrimSpace(string(raw))
	}

	gate.Conditions = len(read.first.conditions)
	gate.Checks = read.first.checks
	gate.CostUSD = roundUSD(read.first.costUSD + read.rerun.costUSD)
	first, last := widen(read.first, read.rerun)
	if !first.IsZero() && last.After(first) {
		gate.WallMs = last.Sub(first).Milliseconds()
	}
	read.mocked = append(append([]string{}, read.first.mocked...), read.rerun.mocked...)
	sort.Strings(read.mocked)
	return gate, read, nil
}

func readPass(root string, dirs []string) (pass, error) {
	out := pass{checks: map[string]bool{}, conditions: map[string]bool{}, mocked: []string{},
		infra: map[string][]string{}}
	clean := map[string]bool{}
	for _, dir := range dirs {
		records, err := LoadRecords(filepath.Join(root, dir))
		if err != nil {
			return out, err
		}
		lane := dir
		if at := strings.Index(dir, string(filepath.Separator)); at >= 0 {
			lane = dir[:at]
		}
		for _, record := range records {
			condition := lane + "/" + record.Name
			out.conditions[condition] = true
			if record.Server.Provider == model.ProviderMock {
				out.mocked = append(out.mocked, condition)
			}
			out.costUSD += record.Usage.CostUSD
			out.first, out.last = span(out.first, out.last, record)
			// A clean record of a condition, such as the second asking of a
			// race, supersedes its infra records.
			if len(record.Infra) > 0 {
				if !clean[condition] {
					out.infra[condition] = record.Infra
				}
				continue
			}
			clean[condition] = true
			delete(out.infra, condition)
			for _, check := range checksOf(record) {
				name := condition + "/" + check.name

				was, already := out.checks[name]
				out.checks[name] = check.passed && (!already || was)
			}
		}
	}
	return out, nil
}

func splitPasses(dirs []string) ([]string, []string) {
	prefix := GateRerunDir + string(filepath.Separator)
	first, rerun := []string{}, []string{}
	for _, dir := range dirs {
		if after, found := strings.CutPrefix(dir, prefix); found {
			rerun = append(rerun, after)
			continue
		}
		if dir == GateRerunDir {
			continue
		}
		first = append(first, dir)
	}
	return first, rerun
}

func widen(first, second pass) (time.Time, time.Time) {
	start, end := first.first, first.last
	if !second.first.IsZero() && (start.IsZero() || second.first.Before(start)) {
		start = second.first
	}
	if second.last.After(end) {
		end = second.last
	}
	return start, end
}

func laneDirs(out string) ([]string, error) {
	dirs := []string{}
	err := filepath.WalkDir(out, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		at, err := filepath.Rel(out, filepath.Dir(path))
		if err != nil || at == "." {
			return err
		}
		if len(dirs) == 0 || dirs[len(dirs)-1] != at {
			dirs = append(dirs, at)
		}
		return nil
	})
	sort.Strings(dirs)
	return dirs, err
}

type held struct {
	name   string
	passed bool
}

func checksOf(record Record) []held {
	out := []held{}
	if record.Road != nil {
		for _, check := range record.Road.Checks {
			out = append(out, held{check.Name, check.Passed})
		}
	}
	if record.Ledger != nil {
		for _, check := range record.Ledger.Checks {
			out = append(out, held{check.Name, check.Passed})
		}
	}
	return out
}

func span(first, last time.Time, record Record) (time.Time, time.Time) {
	if at, err := time.Parse(time.RFC3339, record.StartedAt); err == nil {
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	if at, err := time.Parse(time.RFC3339, record.FinishedAt); err == nil {
		if at.After(last) {
			last = at
		}
	}
	return first, last
}

func flips(before, after map[string]bool, known map[string]bool) map[string]bool {
	flipped := map[string]bool{}
	for name, was := range before {
		if is := after[name]; was && !is && !known[name] {
			flipped[name] = true
		}
	}
	return flipped
}

func conditionsOf(names map[string]bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for name := range names {
		condition, _ := split(name)
		if seen[condition] {
			continue
		}
		seen[condition] = true
		out = append(out, condition)
	}
	sort.Strings(out)
	return out
}

func sortedNames(of map[string]bool) []string {
	out := make([]string, 0, len(of))
	for name := range of {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

const (
	markRegression = "regression"
	markHeld       = "held on rerun"
	markFresh      = "failed on rerun"
	markUnread     = "unread"
)

type change struct {
	name          string
	before, after string
	mark          string
}

func compare(before, after map[string]bool, marks map[string]string) []change {
	names := map[string]bool{}
	for name := range before {
		names[name] = true
	}
	for name := range after {
		names[name] = true
	}
	for name := range marks {
		names[name] = true
	}

	changed := []change{}
	for _, name := range sortedNames(names) {
		was, hadIt := before[name]
		is, hasIt := after[name]
		if mark := marks[name]; mark == "" {
			if hadIt && hasIt && was == is {
				continue
			}
			if !hadIt && !hasIt {
				continue
			}
		}
		changed = append(changed, change{name: name, before: reading(was, hadIt),
			after: reading(is, hasIt), mark: marks[name]})
	}
	return changed
}

func reading(value, present bool) string {
	switch {
	case !present:
		return "—"
	case value:
		return "pass"
	}
	return "FAIL"
}

func gateTable(changed []change) string {
	if len(changed) == 0 {
		return "no check changed its reading\n"
	}
	rows := make([][4]string, 0, len(changed)+1)
	rows = append(rows, [4]string{"condition", "check", "before", "after"})
	for _, moved := range changed {
		condition, check := split(moved.name)
		if moved.mark != "" {
			check += " (" + moved.mark + ")"
		}
		rows = append(rows, [4]string{condition, check, moved.before, moved.after})
	}

	width := [4]int{}
	for _, row := range rows {
		for i, cell := range row {
			if wide := utf8.RuneCountInString(cell); wide > width[i] {
				width[i] = wide
			}
		}
	}
	out := &strings.Builder{}
	for _, row := range rows {
		for i, cell := range row[:3] {
			out.WriteString(cell)
			out.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(cell)+2))
		}
		out.WriteString(row[3] + "\n")
	}
	return out.String()
}

func split(name string) (string, string) {
	if at := strings.LastIndex(name, "/"); at >= 0 {
		return name[:at], name[at+1:]
	}
	return name, ""
}

func gateTotals(gate Gate, had bool, changed, flipped, held, regressions int) string {
	passed, failed, allowed := 0, 0, 0
	known := map[string]bool{}
	for _, name := range gate.Known {
		known[name] = true
	}
	for name, held := range gate.Checks {
		switch {
		case held:
			passed++
		case known[name]:
			allowed++
			failed++
		default:
			failed++
		}
	}
	line := fmt.Sprintf("%d conditions · %d checks · %d passed · %d failed (%d known) · "+
		"%d changed · %d flipped · %d held on rerun · %d regressions · $%.2f · %s\n",
		gate.Conditions, len(gate.Checks), passed, failed, allowed, changed, flipped, held,
		regressions, gate.CostUSD, wall(time.Duration(gate.WallMs)*time.Millisecond))
	if !had {
		line += "no previous summary: this run is the baseline\n"
	}
	return line
}

func mergeKnown(carried, added []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range append(append([]string{}, carried...), added...) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func writeGate(path string, gate Gate) error {
	raw, err := json.MarshalIndent(gate, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func roundUSD(amount float64) float64 {
	return float64(int64(amount*10000+0.5)) / 10000
}

func conditionSet(of map[string][]string) map[string]bool {
	out := map[string]bool{}
	for name := range of {
		out[name] = true
	}
	return out
}

func orNone(fingerprint string) string {
	if fingerprint == "" {
		return "none"
	}
	return fingerprint
}
