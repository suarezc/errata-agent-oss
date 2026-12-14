package runner

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/store"
)

const EventFileMade = "file.made"

const EventFileFailed = "file.failed"

const FileWall = 60 * time.Second

// printPage prints html to PDF on the step's own browser when it holds one, and on
// a browser opened for the print otherwise, and keeps the PDF on the record.
func (r *Runner) printPage(ctx context.Context, task store.Task, step store.Step,
	page store.Artifact, html string, on browser.Session) (store.Artifact, error) {

	printCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), FileWall)
	defer cancel()

	eventIDs := ids(task.ID, step.ID)
	session := on
	if session == nil {
		provider := r.browserProvider()
		opened, bootMs := r.printer(printCtx, provider, eventIDs)
		if opened == nil {
			return r.printFailed(eventIDs, page, "the browser would not open")
		}
		session = opened

		defer func() {
			closeCtx, closeCancel := context.WithTimeout(
				context.WithoutCancel(ctx), 20*time.Second)
			defer closeCancel()
			if r.keepWarm(closeCtx, provider, step, opened, eventIDs, bootMs) {
				return
			}
			r.closeSession(closeCtx, provider, step, opened, eventIDs, "file_printed")
		}()
	}

	printer, ok := browser.CanPrint(session)
	if !ok {
		return r.printFailed(eventIDs, page, "this browser cannot print a page")
	}
	return r.printOne(printCtx, task, step, printer, page, html)
}

func (r *Runner) printer(ctx context.Context, provider browser.Provider,
	eventIDs store.EventIDs) (browser.Session, int64) {

	started := time.Now()
	if standing, boot, took := r.takeWarm(ctx, provider, eventIDs); took {
		return standing, boot
	}
	opened, err := provider.Open(ctx, browser.AgentProfile)
	if err != nil {
		return nil, 0
	}
	return opened, time.Since(started).Milliseconds()
}

func (r *Runner) printOne(ctx context.Context, task store.Task, step store.Step,
	printer browser.Printer, page store.Artifact, html string) (store.Artifact, error) {

	started := time.Now()
	pdf, err := printer.Print(ctx, html)
	if err != nil {
		return r.printFailed(ids(task.ID, step.ID), page, err.Error())
	}
	took := time.Since(started).Milliseconds()
	name := strings.TrimSpace(page.Title)
	name = strings.TrimSuffix(name, path.Ext(name)) + ".pdf"
	file, err := r.keepOnRecord(task, step, newFile{
		Name: name, Data: pdf, Via: "print",
		Body: fmt.Sprintf("%s, printed to PDF: %d pages, %d bytes.",
			strings.TrimSpace(page.Title), browser.PDFPages(pdf), len(pdf)),
		Printed: &Printed{From: page.ID, MS: &took},
	})
	if err != nil {
		return r.printFailed(ids(task.ID, step.ID), page, err.Error())
	}
	return file, nil
}

func (r *Runner) printFailed(eventIDs store.EventIDs, page store.Artifact,
	why string) (store.Artifact, error) {

	_ = r.Store.Append(EventFileFailed, eventIDs, map[string]any{
		"from": page.ID, "title": page.Title, "reason": why,
	})
	return store.Artifact{}, errors.New(why)
}
