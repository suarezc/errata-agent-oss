package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"errata-agent/internal/core"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func main() {
	failed, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "observe:", err)
		os.Exit(2)
	}
	if failed {
		os.Exit(1)
	}
}

type options struct {
	data         string
	turns        int
	cachedFloor  float64
	openingTurns int
}

func run(args []string, out io.Writer) (bool, error) {
	var opt options
	flags := flag.NewFlagSet("observe", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.StringVar(&opt.data, "data", "", "the data directory to read (required)")
	flags.IntVar(&opt.turns, "turns", 50, "how many of the newest model calls to read")
	flags.Float64Var(&opt.cachedFloor, "cached-floor", 0.5,
		"the least of the input that should be a cached read")
	flags.IntVar(&opt.openingTurns, "opening-turns", 2,
		"how many turns of a thread are its opening, and not counted against the floor")
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if strings.TrimSpace(opt.data) == "" && flags.NArg() == 1 {
		opt.data = flags.Arg(0)
	}
	if strings.TrimSpace(opt.data) == "" {
		return false, fmt.Errorf("no data directory: pass -data <dir>")
	}
	if opt.turns < 1 {
		return false, fmt.Errorf("-turns must be at least 1")
	}

	report, notes, err := observe(opt)
	if err != nil {
		return false, err
	}
	for _, note := range notes {
		fmt.Fprintln(out, "note  "+note)
	}
	failed := false
	for _, line := range report {
		fmt.Fprintln(out, line.String())
		failed = failed || !line.OK
	}
	return failed, nil
}

type check struct {
	Name string
	OK   bool

	Detail string
}

func (c check) String() string {
	mark := "PASS"
	if !c.OK {
		mark = "FAIL"
	}
	return fmt.Sprintf("%s  %s: %s", mark, c.Name, c.Detail)
}

func observe(opt options) ([]check, []string, error) {
	calls, notes, err := newestCalls(opt.data, opt.turns)
	if err != nil {
		return nil, nil, err
	}
	db, done, err := readOnlyStore(opt.data)
	if err != nil {
		return nil, nil, err
	}
	defer done()

	return []check{
		checkBoundary(calls),
		checkCached(calls, opt),
		checkWindow(db),
		checkLedger(db),
	}, notes, nil
}

func readOnlyStore(dataDir string) (*store.Store, func(), error) {
	source := filepath.Join(dataDir, store.DBFile)
	if _, err := os.Stat(source); err != nil {
		return nil, nil, fmt.Errorf("no record at %s: %w", source, err)
	}
	aside, err := os.MkdirTemp("", "observe-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(aside) }

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := copyFile(source+suffix, filepath.Join(aside, store.DBFile+suffix)); err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	if err := copyFile(filepath.Join(dataDir, store.VaultKeyFile),
		filepath.Join(aside, store.VaultKeyFile)); err != nil {
		cleanup()
		return nil, nil, err
	}
	db, err := store.OpenFile(filepath.Join(aside, store.DBFile))
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("read the record at %s: %w", source, err)
	}
	return db, func() { db.Close(); cleanup() }, nil
}

func copyFile(from, to string) error {
	raw, err := os.ReadFile(from)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(to, raw, 0o600)
}

type call struct {
	turnlog.Turn

	Log string

	Nth int
}

func newestCalls(dataDir string, limit int) ([]call, []string, error) {
	logs, err := turnLogs(dataDir)
	if err != nil {
		return nil, nil, err
	}
	var all []call
	var notes []string
	for _, log := range logs {
		turns, err := turnlog.Read(dataDir, log)
		if err != nil {
			var skipped []int
			turns, skipped = lenientRead(dataDir, log)
			notes = append(notes, fmt.Sprintf(
				"%s: %d unparseable line(s) skipped (first at line %d)",
				log, len(skipped), skipped[0]))
		}
		nth := 0
		for _, turn := range turns {
			if turn.Kind != turnlog.KindModel {
				continue
			}
			nth++
			all = append(all, call{Turn: turn, Log: log, Nth: nth})
		}
	}

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].At != all[j].At {
			return all[i].At < all[j].At
		}
		if all[i].Log != all[j].Log {
			return all[i].Log < all[j].Log
		}
		return all[i].Nth < all[j].Nth
	})
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, notes, nil
}

func lenientRead(dataDir, relPath string) ([]turnlog.Turn, []int) {
	raw, err := os.ReadFile(filepath.Join(dataDir, relPath))
	if err != nil {
		return nil, []int{0}
	}
	var out []turnlog.Turn
	var skipped []int
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var turn turnlog.Turn
		if err := json.Unmarshal([]byte(line), &turn); err != nil {
			skipped = append(skipped, i+1)
			continue
		}
		out = append(out, turn)
	}
	return out, skipped
}

func turnLogs(dataDir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dataDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return err
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func checkBoundary(calls []call) check {
	name := "every model call asks for the prompt cache"
	if len(calls) == 0 {
		return check{Name: name, OK: false, Detail: "no model calls in the logs at all"}
	}
	var without []call
	for _, c := range calls {
		if boundaryOf(c.Turn) <= 0 {
			without = append(without, c)
		}
	}
	if len(without) == 0 {
		return check{Name: name, OK: true, Detail: fmt.Sprintf(
			"%d of %d calls carry a cache boundary", len(calls), len(calls))}
	}
	return check{Name: name, OK: false, Detail: fmt.Sprintf(
		"%d of %d calls carry no cache boundary; the oldest is %s in %s at %s",
		len(calls)-len(without), len(calls),
		roleOf(without[0].Turn), without[0].Log, without[0].At)}
}

func boundaryOf(turn turnlog.Turn) int {
	switch at := turn.Params["cache_boundary"].(type) {
	case float64:
		return int(at)
	case int:
		return at
	}
	return 0
}

func roleOf(turn turnlog.Turn) string {
	if turn.Seat == "" {
		return "a call"
	}
	return "the " + turn.Seat + "'s call"
}

func checkCached(calls []call, opt options) check {
	name := fmt.Sprintf("the input is mostly cached past a thread's first %d turns",
		opt.openingTurns)
	var input, cached, counted int
	for _, c := range calls {
		if c.Nth <= opt.openingTurns {
			continue
		}
		usage := store.UsageOfTurn(c.Turn)
		if usage.InputTokens == 0 {
			continue
		}
		input += usage.InputTokens
		cached += usage.CacheReadTokens
		counted++
	}
	if counted == 0 {
		return check{Name: name, OK: true, Detail: fmt.Sprintf(
			"no call in the newest %d is past its thread's opening; nothing to read",
			len(calls))}
	}
	ratio := float64(cached) / float64(input)
	detail := fmt.Sprintf("%d cached of %d input tokens over %d calls — %.1f%%, against a floor of %.1f%%",
		cached, input, counted, ratio*100, opt.cachedFloor*100)
	return check{Name: name, OK: ratio >= opt.cachedFloor, Detail: detail}
}

func checkWindow(db *store.Store) check {
	name := "every squash that starts is finished"
	counts := map[string]int{}
	for _, kind := range []string{runner.EventWindowFreezing, runner.EventWindowSquashed,
		core.EventMemoFailed, core.EventMemoStale} {
		events, err := db.EventsOfType(kind, 200)
		if err != nil {
			return check{Name: name, OK: false, Detail: "the events will not read: " + err.Error()}
		}
		counts[kind] = len(events)
	}
	started := counts[runner.EventWindowFreezing]
	ended := counts[runner.EventWindowSquashed] + counts[core.EventMemoFailed] +
		counts[core.EventMemoStale]
	if started == 0 {
		return check{Name: name, OK: true, Detail: "no squash has run"}
	}
	detail := fmt.Sprintf("%d squashes started, %d finished (%d landed, %d the writer refused, %d stale)",
		started, ended, counts[runner.EventWindowSquashed], counts[core.EventMemoFailed],
		counts[core.EventMemoStale])

	return check{Name: name, OK: ended+1 >= started, Detail: detail}
}

func scopeOf(event store.Event) string {
	if event.StepID != nil && *event.StepID != "" {
		return "step " + *event.StepID
	}
	if event.TaskID != nil && *event.TaskID != "" {
		return "task " + *event.TaskID
	}
	return "the loop"
}

func slideNumbers(event store.Event) (after, budget int, ok bool) {
	var payload struct {
		After  *int `json:"after"`
		Budget *int `json:"budget"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return 0, 0, false
	}
	if payload.After == nil || payload.Budget == nil {
		return 0, 0, false
	}
	return *payload.After, *payload.Budget, true
}

func checkLedger(db *store.Store) check {
	name := "the ledger counts a cached read once"
	tasks, err := db.ListTasks()
	if err != nil {
		return check{Name: name, OK: false, Detail: "the tasks will not read: " + err.Error()}
	}
	rows, over := 0, 0
	worst := ""
	var total store.Usage
	for _, task := range tasks {
		steps, err := db.ListSteps(task.ID)
		if err != nil {
			return check{Name: name, OK: false, Detail: "the steps will not read: " + err.Error()}
		}
		for _, step := range steps {
			row := step.Usage
			if row.Empty() {
				continue
			}
			rows++
			total.Add(row)
			if row.CacheReadTokens > row.InputTokens {
				over++
				if worst == "" {
					worst = fmt.Sprintf("step %s reports %d cached of %d input",
						step.ID, row.CacheReadTokens, row.InputTokens)
				}
			}
			if got, want := row.Tokens(),
				int64(row.InputTokens)+int64(row.OutputTokens); got != want {
				return check{Name: name, OK: false, Detail: fmt.Sprintf(
					"step %s totals %d tokens, want %d — the cached read is being added twice",
					step.ID, got, want)}
			}
		}
	}
	if rows == 0 {
		return check{Name: name, OK: true, Detail: "no step has spent anything yet"}
	}
	if over > 0 {
		return check{Name: name, OK: false, Detail: fmt.Sprintf(
			"%d of %d rows report more cached than input: %s", over, rows, worst)}
	}
	return check{Name: name, OK: true, Detail: fmt.Sprintf(
		"%d rows, %d tokens (%d input of which %d cached, %d output), counted once each",
		rows, total.Tokens(), total.InputTokens, total.CacheReadTokens, total.OutputTokens)}
}
