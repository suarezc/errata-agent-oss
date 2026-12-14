//go:build live

package live

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func TestTheFirstTaskOnARealModel(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_LIVE") != "1" {
		t.Skip("the live tier is off: set ERRATA_AGENT_LIVE=1 to spend money")
	}

	dir := evidenceDir(t)
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	models := model.NewRegistry(signIn(t, db))
	needNativeTools(t, models)

	pages, err := browser.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	loop := core.New(db, models, pages)
	t.Logf("provider %s (signed in: %v) · worker %s · record %s",
		models.Selected(), models.SignedIn(),
		model.ModelFor(model.SeatWorker), model.ModelFor(model.SeatWriter))

	report, err := os.ReadFile(filepath.Join("..", "..", "testdata", "quarterly-report.md"))
	if err != nil {
		t.Fatal(err)
	}
	source, err := loop.AddSource("Fernwood Supply Co. — Q2 2026", "quarterly-report.md", string(report))
	if err != nil {
		t.Fatal(err)
	}
	task, err := loop.CreateTask(
		"Recommend where Q3 ad budget should go, and put the spend to me.",
		store.Constraints{}, []string{source.ID})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	started := time.Now()
	runErr := loop.Run(ctx, task.ID)
	t.Logf("the loop ran for %s", time.Since(started).Round(time.Second))
	if runErr != nil {
		t.Errorf("the loop stopped with: %v", runErr)
	}

	thread, err := loop.Thread(task.ID)
	if err != nil {
		t.Fatal(err)
	}

	t.Log("---- the plan the model wrote ----")
	for _, step := range thread.Steps {
		t.Logf("%s [%s] %s — %s", step.ID, step.Kind, step.Title, step.Status)
		t.Logf("    brief: %s", oneLine(step.Brief))
		if class, ok := step.Meta["failureClass"].(string); ok && class != "" {
			t.Logf("    failure: %s (%s)", class, step.ResultDetail)
		}
		if step.Summary != "" {
			t.Logf("    summary: %s", oneLine(step.Summary))
		}
	}

	t.Log("---- the artifacts it produced ----")
	for _, a := range thread.Artifacts {
		t.Logf("%s [%s] %s (%d chars)", a.ID, a.Kind, a.Title, len(a.Body))
	}

	t.Log("---- what it put to the owner ----")
	for _, q := range said(thread.Events) {
		t.Log(q)
	}

	t.Log("---- what the calls cost ----")
	turns, err := turnlog.Read(dir, turnlog.TaskPath(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	calls, tools := len(turns), 0
	for _, step := range thread.Steps {
		own, err := turnlog.Read(dir, step.LogPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, turn := range own {
			if turn.Kind == turnlog.KindTool {
				tools++
				continue
			}
			calls++
		}
	}
	t.Logf("%d model calls, %d tool calls", calls, tools)
	logUsage(t, thread.Usage)

	if len(thread.Steps) == 0 {
		t.Fatal("the model planned nothing that could be run")
	}

	if len(said(thread.Events)) == 0 {
		t.Error("nothing was put to the owner — a spend the goal asked about went " +
			"unsaid, or a step failed; the summaries above say which")
	}
}

func said(events []store.Event) []string {
	out := []string{}
	for _, event := range events {
		if event.Type != notify.EventOutbound {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		out = append(out, oneLine(payload.Text))
	}
	return out
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
