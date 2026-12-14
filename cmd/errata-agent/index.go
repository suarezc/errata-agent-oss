package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"errata-agent/internal/store"
)

var indexUsage = `usage: errata-agent index rebuild [flags]

  rebuild    write the search index again from the record: the standing
             documents, the artifacts, what each step said for itself and the
             conversation. Nothing in the record is touched.

  --data     the data directory to rebuild (default $` + envData + ` or ` +
	defaultData + `)
  --json     print the JSON instead of the text

  errata-agent index rebuild --data data
`

func indexCommand(args []string) error {
	what := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("index", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, indexUsage) }
	data := flags.String("data", env(envData, defaultData), "")
	asJSON := flags.Bool("json", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if what != "rebuild" {
		fmt.Fprint(os.Stderr, indexUsage)
		return fmt.Errorf("index takes rebuild")
	}
	return rebuildRecordIndex(os.Stdout, *data, *asJSON)
}

func rebuildRecordIndex(out io.Writer, data string, asJSON bool) error {
	db, err := store.Open(data)
	if err != nil {
		return err
	}
	defer db.Close()

	done, err := db.RebuildIndex()
	if err != nil {
		return err
	}
	if asJSON {
		return writeIndented(out, done)
	}
	_, err = fmt.Fprintf(out, "%d rows of the record, %d passages indexed.\n",
		done.Rows, done.Passages)
	return err
}
