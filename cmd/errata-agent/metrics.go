package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/metrics"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
)

const metricsUsage = `usage: errata-agent metrics [flags]

  --task     one task's rollup: steps, the wall split, how its hands found
             what they pressed, and the do-overs it spent getting there
  --since    only tasks created on or after this date (2026-09-04, or an
             RFC3339 moment). The table it prints carries waste% — the share
             of the model turns that went on do-overs — and first-try, the
             share of the hands that acted the first time
  --data     the data directory to read (default $` + envData + ` or ` + defaultData + `)
  --uses     what the agent reached for: the tools it called, the hands it
             laid on a page, the credentials it read, the words it spelled
             one keystroke at a time, and what each task declared it would
             need against what it used (a task planned before reach was derived
             in for the tasks that ran before there was one)
  --spend    what the model calls cost, a row per day and a column per seat,
             with the share of the input that was read from cache
  --trials   a directory of trial records to read instead of the store — the
             runs under each label, with that label's totals
  --compare  labels, comma-separated: the ablation view, per fixture, with
             those conditions side by side (implies --trials, defaulting to
             <data>/trials)
  --json     print the JSON instead of the tables

  errata-agent metrics --task t64
  errata-agent metrics --since 2026-09-04
  errata-agent metrics --since 2026-09-04 --uses
  errata-agent metrics --since 2026-09-14 --spend
  errata-agent metrics --trials data/trials
  errata-agent metrics --trials data/trials --compare "ablation A,ablation B"
`

const (
	envData     = "ERRATA_AGENT_DATA"
	defaultData = "data"
)

func metricsCommand(args []string) error {
	flags := flag.NewFlagSet("metrics", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, metricsUsage) }
	task := flags.String("task", "", "")
	since := flags.String("since", "", "")
	data := flags.String("data", env(envData, defaultData), "")
	trials := flags.String("trials", "", "")
	compare := flags.String("compare", "", "")
	uses := flags.Bool("uses", false, "")
	spend := flags.Bool("spend", false, "")
	asJSON := flags.Bool("json", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *compare != "" && *trials == "" {
		*trials = filepath.Join(*data, trial.RecordsSubdir)
	}
	if *trials != "" {
		return printTrials(os.Stdout, *trials, *compare, *asJSON)
	}
	if *spend {
		return printSpend(os.Stdout, *data, *since, *asJSON)
	}
	return printTasks(os.Stdout, *data, *task, *since, *asJSON, *uses)
}

func printSpend(out io.Writer, data, since string, asJSON bool) error {
	opts := metrics.Options{}
	if trimmed := strings.TrimSpace(since); trimmed != "" {
		at, ok := metrics.ParseTime(trimmed)
		if !ok {
			return fmt.Errorf("--since %q is not a date or an RFC3339 time", since)
		}
		opts.Since = at
	}
	db, err := store.Open(data)
	if err != nil {
		return err
	}
	defer db.Close()

	rollup, err := metrics.SpendOf(db, opts)
	if err != nil {
		return err
	}
	if asJSON {
		return writeIndented(out, rollup)
	}
	_, err = fmt.Fprintln(out, metrics.SpendTable(rollup))
	return err
}

func printTasks(out io.Writer, data, task, since string, asJSON, uses bool) error {
	opts := metrics.Options{Task: strings.TrimSpace(task)}
	if trimmed := strings.TrimSpace(since); trimmed != "" {
		at, ok := metrics.ParseTime(trimmed)
		if !ok {
			return fmt.Errorf("--since %q is not a date or an RFC3339 time", since)
		}
		opts.Since = at
	}
	db, err := store.Open(data)
	if err != nil {
		return err
	}
	defer db.Close()

	rolled, err := metrics.All(db, opts)
	if err != nil {
		return err
	}
	if asJSON {
		return writeIndented(out, rolled)
	}

	if uses {
		_, err := fmt.Fprintln(out, metrics.UsesTables(rolled))
		return err
	}

	if opts.Task != "" {
		if len(rolled) == 0 {
			return fmt.Errorf("no task %s in %s", opts.Task, data)
		}
		_, err := fmt.Fprintln(out, metrics.Rollup(rolled[0]))
		return err
	}
	_, err = fmt.Fprintln(out, metrics.TasksTable(rolled))
	return err
}

func printTrials(out io.Writer, dir, compare string, asJSON bool) error {
	records, err := trial.LoadRecords(dir)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return fmt.Errorf("no trial records under %s", dir)
	}
	if asJSON {
		return writeIndented(out, records)
	}
	if _, err := fmt.Fprintln(out, trial.TrialsTable(records)); err != nil {
		return err
	}
	if strings.TrimSpace(compare) == "" {
		return nil
	}
	labels := []string{}
	for _, label := range strings.Split(compare, ",") {
		if trimmed := strings.TrimSpace(label); trimmed != "" {
			labels = append(labels, trimmed)
		}
	}
	_, err = fmt.Fprintln(out, "\n"+trial.CompareTable(records, labels))
	return err
}

func writeIndented(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
