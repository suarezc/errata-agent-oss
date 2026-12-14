package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"errata-agent/internal/core"
	"errata-agent/internal/store"
)

var writerUsage = `usage: errata-agent writer show [flags]

  show       print the one-pager as it stands, and when it was last written

  --data     the data directory to read (default $` + envData + ` or ` + defaultData + `)
  --json     print the JSON instead of the text

  errata-agent writer show --data data
`

func writerCommand(args []string) error {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("writer", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, writerUsage) }
	data := flags.String("data", env(envData, defaultData), "")
	asJSON := flags.Bool("json", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch what {
	case "show":
		return showIndex(os.Stdout, *data, *asJSON)
	default:
		fmt.Fprint(os.Stderr, writerUsage)
		return fmt.Errorf("writer takes show")
	}
}

func showIndex(out io.Writer, data string, asJSON bool) error {
	db, err := store.Open(data)
	if err != nil {
		return err
	}
	defer db.Close()

	onePager, err := db.Index(store.KindOnePager)
	if err != nil {
		if asJSON {
			return writeIndented(out, map[string]any{core.IndexOnePager: ""})
		}
		_, err := fmt.Fprintln(out, "Nothing written yet. The day pass writes the "+
			"one-pager when the owner's day ends.")
		return err
	}
	if asJSON {
		return writeIndented(out, map[string]any{core.IndexOnePager: onePager})
	}
	if strings.TrimSpace(onePager.Notes) != "" {
		if _, err := fmt.Fprintf(out, "%s\n\n%s\n\n(v%d, %d characters, written %s)\n\n",
			onePager.Title, onePager.Notes, onePager.Version,
			len([]rune(onePager.Notes)), onePager.UpdatedAt); err != nil {
			return err
		}
	}

	if notes, err := db.AllNotes(); err == nil && len(notes) > 0 {
		sites := map[string]bool{}
		for _, note := range notes {
			sites[note.Host] = true
		}
		if _, err := fmt.Fprintf(out, "Notes: %d, on %d site(s). "+
			"`errata-agent notes` prints them.\n", len(notes), len(sites)); err != nil {
			return err
		}
	}
	return nil
}
