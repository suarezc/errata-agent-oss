package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"errata-agent/internal/store"
)

var notesUsage = `usage: errata-agent notes [host] [flags]

  With no host: every note there is, by site. With one: that site's own.

  --data     the data directory to read (default $` + envData + ` or ` +
	defaultData + `)
  --json     print the JSON instead of the text

  errata-agent notes --data data
  errata-agent notes hostelworld.com --data data
`

func notesCommand(args []string) error {
	host := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		host, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("notes", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.Usage = func() { fmt.Fprint(os.Stderr, notesUsage) }
	data := flags.String("data", env(envData, defaultData), "the data directory")
	asJSON := flags.Bool("json", false, "print the JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	db, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer db.Close()

	notes := []store.Note{}
	if host == "" {
		notes, err = db.AllNotes()
	} else {
		notes, err = db.NotesFor(host, 1000)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return writeIndented(os.Stdout, notes)
	}
	return printNotes(os.Stdout, notes)
}

func printNotes(out io.Writer, notes []store.Note) error {
	if len(notes) == 0 {
		_, err := fmt.Fprintln(out, "No notes yet. They are written as the work "+
			"meets a site: what worked, where it died, the trap.")
		return err
	}
	site := ""
	for _, note := range notes {
		if note.Host != site {
			site = note.Host
			if _, err := fmt.Fprintf(out, "\n%s\n", site); err != nil {
				return err
			}
		}
		seen := ""
		if note.Seen > 1 {
			seen = fmt.Sprintf(" ×%d", note.Seen)
		}
		if _, err := fmt.Fprintf(out, "  %s · %s%s — %s (%s, by %s)\n",
			note.TaskType, note.Outcome, seen, note.Body, note.At[:10], note.By); err != nil {
			return err
		}
	}
	return nil
}
