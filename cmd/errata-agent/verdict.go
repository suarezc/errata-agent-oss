package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
	"errata-agent/internal/trial"
)

const verdictTrialUsage = `usage: errata-agent trial verdict --sign-in-from <record> [flags]

  --sign-in-from  a record to copy the ChatGPT sign-in out of, read-only for
                  its codex-oauth row (as ` + "`trial base`" + ` reads it)
  --file          the cases (default ` + trial.VerdictFile + `)
  --only          one case, by name, repeatable
  --repeat        how many times each case runs (default 1)
  --out           where the record goes (default ` + trial.DefaultOut + `/verdict)
  --label         why this run was made

It runs the verdict step alone on each case: a fresh record in --out with the sign-in,
the test site served in this process, one watch per case, and one verdict
step per watch. It asks no server and starts no worker. The model and effort
are the verdict seat's: ` + model.EnvVerdictModel + ` and ` + model.EnvVerdictEffort + `,
else their defaults, else the agent's. Code compares each verdict with the
case's want. The ` + "`web`" + ` tool has no index here, and a search returns no results.
`

func verdictTrialCommand(args []string) error {
	flags := flag.NewFlagSet("trial verdict", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, verdictTrialUsage) }
	signIn := flags.String("sign-in-from", "", "")
	file := flags.String("file", trial.VerdictFile, "")
	out := flags.String("out", filepath.Join(trial.DefaultOut, "verdict"), "")
	label := flags.String("label", "", "")
	repeat := flags.Int("repeat", 1, "")
	var only names
	flags.Var(&only, "only", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*signIn) == "" {
		flags.Usage()
		return fmt.Errorf("no record to copy the sign-in out of")
	}
	loaded, err := trial.LoadVerdictCases(*file)
	if err != nil {
		return err
	}
	cases, err := trial.OnlyCases(loaded, only)
	if err != nil {
		return err
	}

	dataDir := filepath.Join(*out, time.Now().UTC().Format("20060102-150405.000")+"-record")
	if _, err := trial.BuildBase(filepath.Join(dataDir, store.DBFile), *signIn); err != nil {
		return err
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	server := &http.Server{Handler: testsite.New(testsite.FixturesDir(), nil),
		ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	site := "http://" + listener.Addr().String()

	db, err := store.Open(dataDir)
	if err != nil {
		return err
	}
	models := model.NewRegistry(keys{db})
	if err := models.CheckModels(); err != nil {
		db.Close()
		return err
	}
	fmt.Printf("verdict step · %s · %s at %s · %d cases × %d · site %s\n",
		models.Selected(), model.ModelFor(model.SeatVerdict), model.EffortFor(model.SeatVerdict),
		len(cases), max(1, *repeat), site)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run, runErr := trial.RunVerdicts(ctx, dataDir, site, models, cases, *repeat,
		func(result trial.VerdictResult) { fmt.Println(result.Line()) })
	db.Close()
	run.Label = *label
	if len(run.Results) > 0 {
		path, err := trial.WriteVerdictRun(*out, run)
		if err != nil {
			return err
		}
		fmt.Println(run.Summary.Line())
		fmt.Println(path)
	}
	return runErr
}
