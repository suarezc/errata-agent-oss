package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
)

const trialUsage = `usage: errata-agent trial [flags] <goal> | --file <trials.json>
       errata-agent trial --seed <dir> | --seed-city <dir> | --seed-memory <dir> | --seed-trip <dir>
       errata-agent trial memory --data <dir> --file ` + trial.MemoryFile + ` [--only <name>]
       errata-agent trial verdict --sign-in-from <record> [--only <name>] [--repeat <n>]
       errata-agent trial base --out <path> --sign-in-from <record> | --mock
       errata-agent trial signed-in --db <record>
       errata-agent trial gate-summary --out <dir> [--write ` + trial.GateFile + `]
       errata-agent trial gate-boxes --prefix <name prefix> --vmids <first>-<last>

  --server   the agent to ask (default $ERRATA_AGENT_SERVER or ` + trial.DefaultServer + `)
  --token    its bearer token (default $ERRATA_AGENT_TOKEN or ` + trial.DefaultToken + `)
  --label    why this run was made — the prompt change it is testing
  --out      where the records go (default ` + trial.DefaultOut + `)
  --file     a JSON array of trials instead of one goal on the command line
  --only     one condition of that file, by name, repeatable. The prompt gate
             runs every condition as a lane of its own, so this is how one
             lane says which condition it is.
  --wait     how long one trial may take (default 20m); a condition that
             carries its own ` + "`wait`" + ` uses that instead
  --poll     how often the thread is read (default 5s)
  --keep     leave a stalled task open instead of cancelling it
  --dated    run each condition on the date its file gives. Without it, a
             condition's ` + "`now`" + ` and the moments its checks name move by
             whole days to today, at the same time of day in $` + trial.EnvBaseTimezone + `;
             a condition with ` + "`keepDate`" + ` stays on its date either way
  --site     which copy of the internal test site this run is against, on this
             box — the ledger is reset and read there, and the goals are
             rewritten from it (default $` + trial.EnvTestsiteURL + ` or ` +
	trial.TestsiteLocal + `)
  --seed     write the record ` + trial.CorrectionFile + ` needs into a data
             directory and stop: the task that closed claiming five reminders
             were set, the standing document it was written into, that task's
             insight entry, and the search that surfaced one pizza place. It
             asks no server and spends no model call.
  --seed-city
             write the one line of the one-pager that ` + trial.ReadsFile + `
             needs — the owner lives in ` + trial.SeedCityName + ` — into a
             data directory and stop. It is the whole record a reads run
             needs, and it is a lane of its own: the correction record is an
             owner in Peoria.
  --seed-memory
             write the record ` + trial.MemoryWorkerFile + ` needs — the owner
             and the person file of ` + trial.SeedMemoryPerson + ` — into a
             data directory and stop.
  --seed-trip
             write the record ` + trial.LookupsFile + ` needs — an owner at home
             in ` + trial.SeedOwnerCity + `, away on a DC trip that the one-pager
             names with its dates and hotel — into a data directory and stop.

$` + trial.EnvTestsitePublicURL + ` is where the *browser* can reach that site.
The browser itself is the server's, not this command's: the server it is asked
of was started with ERRATA_AGENT_BROWSER=kernel, =local, or neither. A server
on the local browser is on this box, so that address is the local one.

A condition may carry a ` + "`now`" + `, and the run pins the agent's clock to it
before the ask. That needs a private server whose clock will take one, which
is what ` + trial.SchedulingFile + ` and ` + trial.CorrectionFile + ` are asked
of. A pinned clock does not tick, so nothing scheduled on such a server ever
comes due: those conditions are about the plan that was made and not about
watching it run, and they end at the wall with the task cancelled.
`

func trialCommand(args []string) error {
	if len(args) > 0 && args[0] == "gate-summary" {
		return gateSummaryCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "base" {
		return baseCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "signed-in" {
		return signedInCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "fingerprint" {
		return fingerprintCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "gate-boxes" {
		return gateBoxesCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "memory" {
		return memoryTrialCommand(args[1:])
	}
	if len(args) > 0 && args[0] == "verdict" {
		return verdictTrialCommand(args[1:])
	}
	flags := flag.NewFlagSet("trial", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, trialUsage) }
	server := flags.String("server", env(trial.EnvServer, trial.DefaultServer), "")
	token := flags.String("token", env(trial.EnvToken, trial.DefaultToken), "")
	label := flags.String("label", "", "")
	out := flags.String("out", trial.DefaultOut, "")
	file := flags.String("file", "", "")
	var only names
	wait := flags.Duration("wait", trial.DefaultWait, "")
	poll := flags.Duration("poll", trial.DefaultPoll, "")
	keep := flags.Bool("keep", false, "")
	dated := flags.Bool("dated", false, "")
	site := flags.String("site", env(trial.EnvTestsiteURL, trial.TestsiteLocal), "")
	flags.Var(&only, "only", "")
	seed := flags.String("seed", "", "")
	city := flags.String("seed-city", "", "")
	memory := flags.String("seed-memory", "", "")
	trip := flags.String("seed-trip", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if data := *trip; data != "" {
		seeded, err := trial.SeedTrip(data)
		if err != nil {
			return err
		}
		fmt.Println(seeded.TripLine())
		return nil
	}
	if data := *memory; data != "" {
		seeded, err := trial.SeedMemoryWorker(data)
		if err != nil {
			return err
		}
		fmt.Println(seeded.MemoryLine())
		return nil
	}

	if data := *seed; data != "" {
		seeded, err := trial.Seed(data)
		if err != nil {
			return err
		}
		fmt.Println(seeded.SeedLine())
		return nil
	}
	if data := *city; data != "" {
		seeded, err := trial.SeedCity(data)
		if err != nil {
			return err
		}
		fmt.Println(seeded.CityLine())
		return nil
	}

	var trials []trial.Trial
	goal := strings.TrimSpace(strings.Join(flags.Args(), " "))
	switch {
	case *file != "" && goal != "":
		return fmt.Errorf("a goal or --file, not both")
	case *file != "":
		loaded, err := trial.Load(*file)
		if err != nil {
			return err
		}
		trials, err = trial.Only(loaded, only)
		if err != nil {
			return err
		}
		if !*dated {
			zone, err := time.LoadLocation(trial.BaseZone())
			if err != nil {
				return err
			}
			if trials, err = trial.Today(trials, time.Now(), zone); err != nil {
				return err
			}
		}
	case goal != "":
		trials = []trial.Trial{{Name: trial.Slug(goal), Goal: goal}}
	default:
		flags.Usage()
		return fmt.Errorf("nothing to ask")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	_, err := trial.Run(ctx, trial.Options{
		Server: *server, Token: *token, Label: *label,
		Out: *out, Wait: *wait, Poll: *poll, Keep: *keep, Root: repoRoot(),
		Site: *site, Stdout: os.Stdout,
	}, trials)
	return err
}

const memoryTrialUsage = `usage: errata-agent trial memory --data <dir> --file <trials.json> [flags]

  --data     the data directory the passes run on; each condition seeds it first
  --file     the conditions, each with a ` + "`memory`" + ` pass (` + trial.MemoryFile + `)
  --only     one condition of that file, by name, repeatable
  --out      where the records go (default ` + trial.DefaultOut + `)
  --label    why this run was made

Each condition seeds its record, runs one day or week pass of the writer with
the models this record signs in to, and reads the tree and the record the
pass leaves. It asks no server.
`

func memoryTrialCommand(args []string) error {
	flags := flag.NewFlagSet("trial memory", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, memoryTrialUsage) }
	data := flags.String("data", "", "")
	file := flags.String("file", trial.MemoryFile, "")
	out := flags.String("out", trial.DefaultOut, "")
	label := flags.String("label", "", "")
	var only names
	flags.Var(&only, "only", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*data) == "" {
		flags.Usage()
		return fmt.Errorf("no data directory to run the passes on")
	}
	if isServedRecord(filepath.Join(*data, store.DBFile)) {
		return fmt.Errorf("%s is the live record, and a memory condition seeds it", *data)
	}
	loaded, err := trial.Load(*file)
	if err != nil {
		return err
	}
	trials, err := trial.Only(loaded, only)
	if err != nil {
		return err
	}
	db, err := store.Open(*data)
	if err != nil {
		return err
	}
	models := model.NewRegistry(keys{db})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	records, err := trial.RunMemory(ctx, *data, *out, *label, models, trials)
	db.Close()
	for _, record := range records {
		if record.Road != nil {
			fmt.Printf("%s: %d of %d checks\n", record.Name, record.Road.Passed, record.Road.Total)
		}
	}
	return err
}

const baseUsage = `usage: errata-agent trial base --out <path> --sign-in-from <record>
       errata-agent trial base --out <path> --mock

  --out            where the record is written; an existing path is refused
  --sign-in-from   a record to copy the ChatGPT sign-in out of. The file is
                   opened read-only for its codex-oauth row: no migration
                   runs on it and its memory tree is not touched. A base
                   without one feeds every lane the scripted mock, so one
                   of these two is required.
  --mock           build it anyway, saying so: nothing a lane on this record
                   reports is a live reading

It opens a store the way the server does, so every migration in this build
runs, mints the homepage and owner keys, and writes the test site's login, the
Twilio account (` + trial.EnvBaseTwilioSID + `/` + trial.EnvBaseTwilioToken + `,
else a placeholder the stub accepts), and the owner: name
(` + trial.EnvBaseOwnerName + `, default ` + trial.BaseOwnerName + `), email
(` + trial.EnvBaseOwnerEmail + `, default ` + trial.BaseOwnerEmail + `), phone
(` + trial.EnvBasePhone + `) and place (` + trial.EnvBaseTimezone + `, default
` + trial.BaseTimezone + `).
`

func baseCommand(args []string) error {
	flags := flag.NewFlagSet("trial base", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, baseUsage) }
	out := flags.String("out", "", "")
	from := flags.String("sign-in-from", "", "")
	mock := flags.Bool("mock", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		flags.Usage()
		return fmt.Errorf("nowhere to write the base record")
	}

	if strings.TrimSpace(*from) == "" && !*mock {
		return fmt.Errorf("%w: pass --sign-in-from <record> to carry one, or --mock "+
			"to build a base every lane answers on the mock", trial.ErrNoSignIn)
	}
	built, err := trial.BuildBase(*out, *from)
	if err != nil {
		return err
	}
	fmt.Println(built.Line())
	fmt.Println(built.SignInLine())
	return nil
}

const signedInUsage = `usage: errata-agent trial signed-in --db <record>

  --db       the record to read; the file is opened read-only and no
             migration runs on it

Exit 0 prints ` + "`sign-in: codex-oauth`" + `, exit 1 prints ` + "`sign-in: none`" + `.
A row that will not parse is none: it selects a provider that fails every call.
`

func signedInCommand(args []string) error {
	flags := flag.NewFlagSet("trial signed-in", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, signedInUsage) }
	db := flags.String("db", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*db) == "" {
		flags.Usage()
		return fmt.Errorf("no record to read")
	}
	signedIn, err := trial.SignedIn(*db)
	if err != nil {
		return err
	}
	if !signedIn {
		fmt.Println("sign-in: none")
		return fmt.Errorf("%s carries no usable ChatGPT sign-in: sign in on that "+
			"record with `errata-agent login`", *db)
	}
	fmt.Println("sign-in: " + model.ProviderCodexOAuth)
	return nil
}

const gateUsage = `usage: errata-agent trial gate-summary --out <dir> [flags]

  --out      the run's output directory: one subdirectory per trials file
  --write    where the summary goes, and the summary it is ratcheted against
             (default ` + trial.GateFile + `; empty writes nothing)
  --known    a check allowed to fail, by full name, repeatable. The list is
             carried forward from the previous summary and only added to.
  --flipped  print the conditions to run again, one <file>/<condition> per
             line, and write nothing: each has a check that flipped or a
             failure outside the agent
  --mock     allow lanes the mock answered
  --rebaseline
             write this run as the pin without comparing it with the old one,
             once after the harness changes

A check that passed in the previous summary and fails now, and is not known,
has flipped. A check the previous summary holds that this run did not read
counts as failed. A flip is a regression only when it fails again on the rerun
the gate script runs into <out>/` + trial.GateRerunDir + `.

A record that lists infra failures (a failed model call, an owner model that
could not be asked, a read of the agent's log that failed) has no check read.
Its condition is run again, and the rerun's checks are used when its record
lists none.

The table is printed, nothing is written, and this exits 1 when:
  - a condition failed outside the agent and its rerun did too
  - the fingerprint in <out>/` + trial.GateHarnessFile + ` (errata-agent trial fingerprint) is not
    the previous summary's, unless --rebaseline
  - the run has fewer conditions than the previous summary
  - a flip is a regression
  - a lane's record says the ` + model.ProviderMock + ` provider replied, unless --mock
With --rebaseline, only the first and the last of these refuse the run.
`

func gateSummaryCommand(args []string) error {
	flags := flag.NewFlagSet("trial gate-summary", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, gateUsage) }
	out := flags.String("out", "", "")
	write := flags.String("write", trial.GateFile, "")
	mock := flags.Bool("mock", false, "")
	flipped := flags.Bool("flipped", false, "")
	rebaseline := flags.Bool("rebaseline", false, "")
	var known names
	flags.Var(&known, "known", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		flags.Usage()
		return fmt.Errorf("no run to summarise")
	}
	_, err := trial.Summarise(trial.GateOptions{
		Out: *out, Write: *write, Known: known, Mock: *mock, Flipped: *flipped,
		Rebaseline: *rebaseline, Commit: headCommit(), Stdout: os.Stdout,
	})
	return err
}

type names []string

func (n *names) String() string     { return strings.Join(*n, ",") }
func (n *names) Set(v string) error { *n = append(*n, v); return nil }

func headCommit() string {
	found, err := exec.Command("git", "-C", repoRoot(), "rev-parse", "HEAD").Output()
	if err != nil {
		return "dev"
	}
	return strings.TrimSpace(string(found))
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	working, _ := os.Getwd()
	return working
}

const fingerprintUsage = `usage: errata-agent trial fingerprint [--settings "<lane settings>"]

Prints the fingerprint of the harness in this tree: the trial runner, the test
site, the owner model's endpoint, the Twilio stub, the gate's scripts, the
trials files except ` + trial.GateFile + `, and the lane settings given. The gate
script writes it to <out>/` + trial.GateHarnessFile + `.
`

func fingerprintCommand(args []string) error {
	flags := flag.NewFlagSet("trial fingerprint", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, fingerprintUsage) }
	settings := flags.String("settings", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	print, err := trial.HarnessPrint(repoRoot(), *settings)
	if err != nil {
		return err
	}
	fmt.Println(print)
	return nil
}
