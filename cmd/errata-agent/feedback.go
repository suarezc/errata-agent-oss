package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"errata-agent/internal/store"
)

var feedbackUsage = `usage: errata-agent feedback [flags]

  The reports the agent filed for review, newest first. The record is read
  read-only, so a running server's record is safe to read.

  --data     the data directory to read (default $` + envData + ` or ` +
	defaultData + `)
  --limit    how many reports (default 50)
  --json     print the JSON instead of the text
`

func feedbackCommand(args []string) error {
	flags := flag.NewFlagSet("feedback", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.Usage = func() { fmt.Fprint(os.Stderr, feedbackUsage) }
	data := flags.String("data", env(envData, defaultData), "the data directory")
	limit := flags.Int("limit", 50, "how many reports")
	asJSON := flags.Bool("json", false, "print the JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	reports, err := store.ReadFeedback(filepath.Join(*data, store.DBFile), *limit)
	if err != nil {
		return err
	}
	return printFeedback(os.Stdout, reports, *asJSON)
}

func printFeedback(out io.Writer, reports []store.FeedbackReport, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(reports)
	}
	if len(reports) == 0 {
		fmt.Fprintln(out, "No reports filed.")
		return nil
	}
	for _, report := range reports {
		fmt.Fprintf(out, "%s  %s  task %s  step %s\n", report.ID, report.At, report.TaskID, report.StepID)
		fmt.Fprintf(out, "  %s\n\n", report.Text)
	}
	return nil
}
