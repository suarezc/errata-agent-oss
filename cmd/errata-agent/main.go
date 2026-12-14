package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"errata-agent/internal/boxes"
	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/server"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
	"errata-agent/internal/turnlog"
)

const usage = "usage: errata-agent serve | login | logout | google-login | " +
	"google-logout | trial | metrics | writer | " +
	"notes | feedback | " +
	"trip-to-fixture | index | consolidate | shadow | shares"

var commit string

func main() {
	if commit != "" {
		turnlog.Commit = commit
	}
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	var err error
	switch command {
	case "serve":
		err = serve()
	case "login":
		err = login()
	case "logout":
		err = logout()
	case "google-login":
		err = googleLogin(os.Args[2:])
	case "google-logout":
		err = googleLogout(os.Args[2:])
	case "trial":
		err = trialCommand(os.Args[2:])
	case "metrics":
		err = metricsCommand(os.Args[2:])
	case "writer":
		err = writerCommand(os.Args[2:])
	case "notes":
		err = notesCommand(os.Args[2:])
	case "feedback":
		err = feedbackCommand(os.Args[2:])
	case "trip-to-fixture":
		err = tripToFixtureCommand(os.Args[2:])
	case "index":
		err = indexCommand(os.Args[2:])
	case "consolidate":
		err = consolidateCommand(os.Args[2:])
	case "shadow":
		err = shadowCommand(os.Args[2:])
	case "shares":
		err = sharesCommand(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "errata-agent:", err)

		if errors.Is(err, browser.ErrBrowser) || errors.Is(err, trial.ErrNoSignIn) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func serve() error {
	cfg, err := server.ConfigFromEnv()
	if err != nil {
		return err
	}
	ctx, err := server.NewContext(cfg)
	if err != nil {
		return err
	}
	srv := server.New(ctx)
	if err := srv.Start(); err != nil {
		ctx.Close()
		return err
	}

	reaping, stopReaping := context.WithCancel(context.Background())
	defer stopReaping()
	go ctx.Core.ReapKeptBrowsers(reaping)

	go ctx.Core.TickEvery(reaping, core.DefaultTickInterval)

	if ctx.Boxes != nil {
		go ctx.Boxes.ReconcileEvery(reaping, boxes.DefaultReconcile)
	}
	fmt.Println(srv.Banner())
	browserSet := strings.TrimSpace(os.Getenv(browser.EnvBrowser)) != ""
	runner.ReportNoBrowser(!browserSet)
	fmt.Println("  " + browserLine(ctx.Browser, browserSet))
	fmt.Println("  " + linksLine(home.Base(ctx.Store)))
	if ctx.Embed.Line != "" {
		fmt.Println("  " + ctx.Embed.Line)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	fmt.Println("\nstopping — letting anything in flight land")

	shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return srv.Close(shutdown)
}

func openStore() (*store.Store, error) {
	cfg, err := server.ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	return store.Open(cfg.DataDir)
}

func login() error {
	db, err := openStore()
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, cancel := signalContext()
	defer cancel()
	account, err := RunLogin(ctx, db, LoginOptions{Out: os.Stdout})
	if err != nil {
		return err
	}
	fmt.Printf("\nSigned in. ChatGPT account %s — the model provider is now %s.\n",
		account, model.Label(model.ProviderCodexOAuth))
	return nil
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func logout() error {
	db, err := openStore()
	if err != nil {
		return err
	}
	defer db.Close()

	removed, err := RunLogout(db)
	if err != nil {
		return err
	}
	if removed == 0 {
		fmt.Println("Nothing to forget: there was no stored sign-in.")
		return nil
	}
	fmt.Printf("Signed out — %d stored sign-in(s) removed.\n", removed)
	return nil
}
