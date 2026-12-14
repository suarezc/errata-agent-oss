package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/treecompare"
	"errata-agent/internal/trial"
)

var shadowUsage = `usage: errata-agent shadow pass --db <path> --day <date> [--week] [--live]
                                [--sign-in <record>]
       errata-agent shadow compare --data <dir> --from <date> --to <date>
                                   [--live-tree <dir>] [--shadow-tree <dir>]
                                   [--checks ` + trial.MemoryFile + `]

The shadow memory is a second tree, ` + core.ShadowTreeDir + `/ beside ` + store.MemoryDir + `/ in the
data directory. A server writes it only with ` + core.EnvShadowMemory + `=1: then each
day and week the live writer writes up is written up again into it, after the
live pass, on the same record and the same model and effort. No turn reads it.
Its model calls and turn logs go to ` + core.ShadowDir + `/, not to the live record.

pass     runs only the shadow pass for a day, or with --week for the week ending
         on that day, against the record at --db. --live permits the live record
         at ` + liveRecord + `, which is refused otherwise. --sign-in reads the
         ChatGPT sign-in from that record, read-only, and never refreshes it,
         so a pass on a copy leaves the sign-in of the server that holds it alone.

compare  reads both trees and prints, for each, the files and bytes of each
         layer (top: the page every turn is shown; notes: the days and weeks;
         pages: everything else), the notes dated from --from to --to, the top
         page's words, and whether the tree passes each check in --checks.
         The checks were written for seeded records, so on a real tree they
         say whether its layout and links would satisfy them, not whether it
         remembered a seeded fact.

         Answer quality is not measured here. To measure it, copy a data
         directory twice; in one copy, write memory-shadow/top.md into the
         one-pager (the structural-facts index) and put memory-shadow/ in
         place of memory/; run the same trials with ` + "`errata-agent trial`" + ` against a
         private server on each copy; and compare the graded checks.
`

func shadowCommand(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, shadowUsage)
		return fmt.Errorf("shadow needs pass or compare")
	}
	switch args[0] {
	case "pass":
		return shadowPassCommand(args[1:])
	case "compare":
		return shadowCompareCommand(os.Stdout, args[1:])
	}
	fmt.Fprint(os.Stderr, shadowUsage)
	return fmt.Errorf("shadow takes pass or compare, not %q", args[0])
}

func shadowPassCommand(args []string) error {
	flags := flag.NewFlagSet("shadow pass", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, shadowUsage) }
	path := flags.String("db", "", "")
	day := flags.String("day", "", "")
	week := flags.Bool("week", false, "")
	live := flags.Bool("live", false, "")
	signIn := flags.String("sign-in", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*path) == "" || strings.TrimSpace(*day) == "" {
		fmt.Fprint(os.Stderr, shadowUsage)
		return fmt.Errorf("shadow pass needs --db and --day")
	}
	if isLiveRecord(*path) && !*live {
		return fmt.Errorf("%s is the live record: a pass spends model calls. Run it on a "+
			"copy, or say --live", *path)
	}
	db, err := store.OpenFile(*path)
	if err != nil {
		return err
	}
	defer db.Close()
	models := model.NewRegistry(keys{db})
	if record := strings.TrimSpace(*signIn); record != "" {
		models.SharedSignIn = func() (string, bool) {
			secret, found, err := store.ReadProviderKeySecret(record, model.ProviderCodexOAuth)
			return secret, err == nil && found && secret != ""
		}
	}
	loop := core.New(db, models, nil)
	run := loop.ShadowDay
	if *week {
		run = loop.ShadowWeek
	}
	pass, err := run(context.Background(), *day)
	raw, _ := json.Marshal(pass)
	fmt.Println(string(raw))
	return err
}

func shadowCompareCommand(out io.Writer, args []string) error {
	flags := flag.NewFlagSet("shadow compare", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, shadowUsage) }
	data := flags.String("data", "", "")
	liveTree := flags.String("live-tree", "", "")
	shadowTree := flags.String("shadow-tree", "", "")
	from := flags.String("from", "", "")
	to := flags.String("to", "", "")
	checks := flags.String("checks", trial.MemoryFile, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *liveTree == "" && *data != "" {
		*liveTree = filepath.Join(*data, store.MemoryDir)
	}
	if *shadowTree == "" && *data != "" {
		*shadowTree = filepath.Join(*data, core.ShadowTreeDir)
	}
	if *liveTree == "" || *shadowTree == "" {
		fmt.Fprint(os.Stderr, shadowUsage)
		return fmt.Errorf("shadow compare needs --data, or both --live-tree and --shadow-tree")
	}
	trials, err := trial.Load(*checks)
	if err != nil {
		return err
	}
	trees := []treecompare.Tree{}
	for _, side := range []struct{ name, root string }{{"live", *liveTree},
		{"shadow", *shadowTree}} {
		tree, err := treecompare.Read(side.name, side.root, *from, *to)
		if err != nil {
			return err
		}
		tree.RunChecks(trials)
		trees = append(trees, tree)
	}
	treecompare.Report(out, *from, *to, trees...)
	return nil
}
