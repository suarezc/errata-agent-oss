package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

var consolidateUsage = `usage: errata-agent consolidate --db <path> --day <date> [--week]

  --db     the record to write, by its own path (` + store.DBFile + ` in a data
           directory). Required.
  --day    the date to write up, in the owner's own timezone: 2026-09-11
  --week   also write up the week ending on that day, out of its seven days
  --live   permit the live record at ` + liveRecord + `, which is refused otherwise

  Both are one model call to the writer. With the mock provider set
  they cost nothing:

  errata-agent consolidate --db ` + "`pwd`" + `/copy.db --day 2026-09-11
`

const liveRecord = "data/" + store.DBFile

func consolidateCommand(args []string) error {
	flags := flag.NewFlagSet("consolidate", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, consolidateUsage) }
	path := flags.String("db", "", "")
	day := flags.String("day", "", "")
	week := flags.Bool("week", false, "")
	live := flags.Bool("live", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	return consolidate(os.Stdout, *path, *day, *week, *live)
}

func consolidate(out io.Writer, path, day string, week, live bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		fmt.Fprint(os.Stderr, consolidateUsage)
		return fmt.Errorf("consolidate needs --db: the record to write")
	}
	if strings.TrimSpace(day) == "" {
		fmt.Fprint(os.Stderr, consolidateUsage)
		return fmt.Errorf("consolidate needs --day: the date to write up")
	}
	if isLiveRecord(path) && !live {
		return fmt.Errorf("%s is the live record: a pass writes documents and spends "+
			"a model call. Run it on a copy, or say --live", path)
	}
	db, err := store.OpenFile(path)
	if err != nil {
		return err
	}
	defer db.Close()

	loop := core.New(db, model.NewRegistry(keys{db}), nil)
	ctx := context.Background()
	written, err := loop.ConsolidateDay(ctx, day)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s %s (%s, version %d, %d characters)\n",
		written.Kind, written.Title, written.ID, written.Version, len([]rune(written.Notes)))
	if week {
		rolled, err := loop.ConsolidateWeek(ctx, day)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %s (%s, version %d, %d characters)\n",
			rolled.Kind, rolled.Title, rolled.ID, rolled.Version, len([]rune(rolled.Notes)))
	}
	fmt.Fprintf(out, "one-pager: %d characters\n", len([]rune(loop.OnePager())))
	return nil
}

func isLiveRecord(path string) bool {
	got := canonicalPath(path)
	for _, live := range []string{liveRecord,
		filepath.Join(env(envData, defaultData), store.DBFile)} {
		if canonicalPath(live) == got {
			return true
		}
	}
	return filepath.Base(got) == store.DBFile && filepath.Base(filepath.Dir(got)) == defaultData
}

// isServedRecord is true only for data/errata-agent.db under the working directory.
// isLiveRecord also matches any file named errata-agent.db in a directory called data,
// which includes the data directory of a trial lane.
func isServedRecord(path string) bool {
	return canonicalPath(path) == canonicalPath(liveRecord)
}

func canonicalPath(path string) string {
	whole, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(whole); err == nil {
		return real
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(whole)); err == nil {
		return filepath.Join(dir, filepath.Base(whole))
	}
	return whole
}

type keys struct{ store *store.Store }

func (k keys) Load(provider string) (string, bool) {
	secret, found, err := k.store.ProviderKeySecret(provider)
	if err != nil {
		return "", false
	}
	return secret, found
}

func (k keys) Store(provider, label, secret string) error {
	_, err := k.store.SetProviderKey(provider, label, secret)
	return err
}
