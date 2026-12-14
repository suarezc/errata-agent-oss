//go:build live

package live

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const TheBrowserTask = "Find three organizations in the space industry that would buy " +
	"wildfire-measurement satellite data. Use web search to find candidates, confirm each " +
	"on its own website with the browser, and draft one short email to each."

func TestTheBrowserTaskOnARealModelAndARealBrowser(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_LIVE") != "1" {
		t.Skip("the live tier is off: set ERRATA_AGENT_LIVE=1 to spend money")
	}
	if strings.TrimSpace(os.Getenv(browser.EnvKernelKey)) == "" {
		t.Skipf("no %s: this task needs a real browser", browser.EnvKernelKey)
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("no `npx` on PATH: the browser worker drives the page through " +
			browser.PlaywrightMCPPackage)
	}

	dir := evidenceDir(t)
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	models := model.NewRegistry(signIn(t, db))
	needNativeTools(t, models)
	kernel, err := browser.NewKernel()
	if err != nil {
		t.Fatal(err)
	}
	loop := core.New(db, models, kernel)
	t.Logf("provider %s (signed in: %v) · worker %s · record %s · browser %s",
		models.Selected(), models.SignedIn(), model.ModelFor(model.SeatWorker),
		model.ModelFor(model.SeatWriter), kernel.ID())

	task, err := loop.CreateTask(TheBrowserTask, store.Constraints{
		Notes: "We are Errata, a company that would sell the data. Nothing is to be sent: " +
			"the emails are drafts for the owner to read.",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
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
		if integration, ok := step.Meta["integration"].(string); ok && integration != "" {
			t.Logf("    integration: %s", integration)
		}
		if live, ok := step.Meta["liveView"].(string); ok && live != "" {
			t.Logf("    live view: %s", live)
		}

		if kept, ok := step.Meta["keptUntil"].(string); ok && kept != "" {
			t.Logf("    browser kept until: %s", kept)
		}
		if closed, ok := step.Meta["browserClosed"].(string); ok && closed != "" {
			t.Logf("    browser closed: %s", closed)
		}
		if class, ok := step.Meta["failureClass"].(string); ok && class != "" {
			t.Logf("    failure: %s (%s)", class, step.ResultDetail)
		}
		if session, ok := step.Meta["kernelSession"].(string); ok && session != "" {
			t.Logf("    kernel session: %s", session)
		}
		if step.Summary != "" {
			t.Logf("    summary: %s", oneLine(step.Summary))
		}
	}

	t.Log("---- what it did in the browser, and what it searched for ----")
	for _, step := range thread.Steps {
		turns, err := turnlog.Read(dir, step.LogPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, turn := range turns {
			switch turn.Kind {
			case turnlog.KindAction:
				t.Logf("%s #%d %s %s → %s [%s]",
					step.ID, turn.N, turn.ToolName, oneLine(turn.ToolInput),
					firstChars(oneLine(turn.ToolOutput), 160), turn.Screenshot)
			case turnlog.KindTool:
				t.Logf("%s #%d tool %s(%s) → %d chars",
					step.ID, turn.N, turn.ToolName, oneLine(turn.ToolInput), len(turn.ToolOutput))
			case turnlog.KindModel:

				if head := snapshotHead(turn.Prompt); head != "" {
					t.Logf("%s #%d saw: %s", step.ID, turn.N, head)
				}
			}
		}
	}

	t.Log("---- the artifacts it produced ----")
	for _, a := range thread.Artifacts {
		path, _ := a.Meta["path"].(string)
		if path != "" {
			t.Logf("%s [%s] %s → %s", a.ID, a.Kind, a.Title, path)
			continue
		}
		t.Logf("%s [%s] %s (%d chars)", a.ID, a.Kind, a.Title, len(a.Body))
	}

	t.Log("---- the drafts, in full ----")
	for _, a := range thread.Artifacts {
		if a.Kind == store.KindDraft {
			t.Logf("=== %s: %s ===\n%s", a.ID, a.Title, a.Body)
		}
	}

	t.Log("---- what it put to the owner ----")
	for _, q := range said(thread.Events) {
		t.Log(q)
	}

	t.Log("---- what the calls cost ----")
	taskTurns, err := turnlog.Read(dir, turnlog.TaskPath(task.ID))
	if err != nil {
		t.Fatal(err)
	}
	calls, tools, actions, shots := len(taskTurns), 0, 0, 0
	for _, step := range thread.Steps {
		own, err := turnlog.Read(dir, step.LogPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, turn := range own {
			switch turn.Kind {
			case turnlog.KindTool:
				tools++
			case turnlog.KindAction:
				actions++
			default:
				calls++
			}
			if turn.Screenshot != "" {
				shots++
			}
		}
	}
	t.Logf("%d model calls, %d tool calls, %d browser actions, %d screenshots",
		calls, tools, actions, shots)
	logUsage(t, thread.Usage)

	if len(thread.Steps) == 0 {
		t.Fatal("the model planned nothing that could be run")
	}
	if actions == 0 {
		t.Error("the browser was never driven — either no browser step was planned, " +
			"or every one of them failed before it acted; the summaries above say which")
	}
	if drafts := countKind(thread.Artifacts, store.KindDraft); drafts < 3 {
		t.Errorf("drafts = %d — the ask was one email to each of three organizations", drafts)
	}
}

func snapshotHead(prompt string) string {
	at := strings.Index(prompt, "<snapshot ")
	if at < 0 {
		return ""
	}
	rest := prompt[at:]
	lines := strings.SplitN(rest, "\n", 4)
	if len(lines) < 2 {
		return ""
	}
	return firstChars(oneLine(strings.Join(lines[:3], " ")), 200)
}

func firstChars(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "…"
}

type vault struct{ db *store.Store }

func (v vault) Load(provider string) (string, bool) {
	secret, found, err := v.db.ProviderKeySecret(provider)
	if err != nil {
		return "", false
	}
	return secret, found
}

func (v vault) Store(provider, label, secret string) error {
	_, err := v.db.SetProviderKey(provider, label, secret)
	return err
}

func countKind(artifacts []store.Artifact, kind store.ArtifactKind) int {
	n := 0
	for _, a := range artifacts {
		if a.Kind == kind {
			n++
		}
	}
	return n
}
