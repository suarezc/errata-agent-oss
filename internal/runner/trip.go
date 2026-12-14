package runner

import (
	"context"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/trips"
	"errata-agent/internal/turnlog"
)

const EventTripCaptured = "trip.captured"

const TripBurst = time.Minute

type tripBrowser interface {
	tripBrowser() (browser.Session, browser.Toolbox)
}

func (b *browserTools) tripBrowser() (browser.Session, browser.Toolbox) {
	return b.session, b.toolbox
}

type tripCapture struct {
	task store.Task
	step store.Step
	kind string
	rule string
	call *trips.Call

	reason string

	snapshot string
	session  browser.Session
	toolbox  browser.Toolbox
}

func (r *Runner) captureTrip(ctx context.Context, in tripCapture) string {
	if r == nil || r.Store == nil || in.session == nil {
		return ""
	}

	gather, done := detached(ctx)
	defer done()

	snapshot := in.snapshot
	if snapshot == "" && in.toolbox != nil {
		snapshot, _ = readSnapshot(gather, in.toolbox)
	}
	capture := trips.Capture{
		DataDir: r.Store.DataDir(), TaskID: in.task.ID, StepID: in.step.ID,
		Kind: in.kind, Rule: in.rule, Call: in.call, Reason: in.reason,
		Snapshot: snapshot, Model: model.ModelFor(model.SeatWorker),
		Commit: turnlog.Commit, At: r.now(), Scrub: r.tripScrub(in.step.ID),
	}
	if in.toolbox != nil {
		value, err := readThrough(gather, in.toolbox, trips.PageCode())
		if err != nil {
			capture.PageErr = err.Error()
		} else if page, err := trips.ParsePage(value); err != nil {
			capture.PageErr = err.Error()
		} else {
			capture.Page = page
		}
	} else {
		capture.PageErr = "there was no driver on this browser to read the page with"
	}

	url := capture.Page.URL
	if url == "" {
		url = PageURLOf(snapshot)
	}
	call := ""
	if in.call != nil {
		call = in.call.Name + " " + in.call.Arguments
	}
	if trips.Recently(capture.DataDir, in.step.ID, url, call, capture.At, TripBurst) {
		return ""
	}
	if png, err := in.session.Screenshot(gather); err == nil {
		capture.Screenshot = png
	}
	trip, err := trips.Write(capture)
	if err != nil {
		return ""
	}
	_ = r.Store.Append(EventTripCaptured, ids(in.task.ID, in.step.ID), map[string]any{
		"id": trip.ID, "kind": trip.Kind, "url": trip.URL,
	})
	return trip.ID
}

func (r *Runner) tripScrub(stepID string) func(string) string {
	held := r.secretsFor(stepID)
	onFile := r.secretsOnFile()
	return func(text string) string {
		return trips.Scrub(held.Scrub(text), onFile)
	}
}

func (r *Runner) secretsOnFile() []string {
	out := []string{}
	if accounts, err := r.Store.ListAccounts(); err == nil {
		for _, account := range accounts {
			if login, found, err := r.Store.NamedLogin(account.ID); err == nil && found {
				out = append(out, login.Password)
			}
		}
	}
	if keys, err := r.Store.ListProviderKeys(); err == nil {
		for _, key := range keys {
			if secret, found, err := r.Store.ProviderKeySecret(key.Provider); err == nil && found {
				out = append(out, secret)
			}
		}
	}
	return out
}

func (b *browserTools) notOnPage(ctx context.Context, call model.FunctionCall, reason string) {

	page, err := readSnapshot(ctx, b.toolbox)
	if err == nil {
		page, _ = b.addressed(ctx, page)
	}
	b.runner.captureTrip(ctx, tripCapture{
		task: b.task, step: b.step, kind: trips.KindNotOnPage,
		call:   &trips.Call{Name: call.Name, Arguments: argumentsOf(call)},
		reason: reason, snapshot: page, session: b.session, toolbox: b.toolbox,
	})
}
