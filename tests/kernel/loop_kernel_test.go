//go:build kernel

package kernel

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
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const brief = "open example.com and follow the link off it"

func TestTheWorkerLoopDrivesARealBrowser(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_KERNEL_TEST") != "1" {
		t.Skip("the Kernel tier is off: set ERRATA_AGENT_KERNEL_TEST=1 to spend money")
	}
	if strings.TrimSpace(os.Getenv(browser.EnvKernelKey)) == "" {
		t.Skipf("no %s", browser.EnvKernelKey)
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("no `npx` on PATH: the browser worker drives the page through " +
			browser.PlaywrightMCPPackage)
	}
	t.Setenv(model.EnvProvider, model.ProviderMock)

	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{
		{
			When: brief, Unless: "Example Domain",
			Call: model.Calls("browser_navigate", `{"url": "https://example.com"}`),
		},
		{When: "Example Domain", Call: model.Calls("finish", `{
"deliver": [], "lead": null,
"status": "done",
"summary": "example.com loaded and its snapshot named the link off it.",
"artifacts": [{"kind": "evidence", "title": "What example.com says", "body": "Example Domain, with one link."}],
"failure": null}`)},
	}

	kernel, err := browser.NewKernel()
	if err != nil {
		t.Fatal(err)
	}

	kernel.Headless = false
	loop := core.New(db, models, kernel)

	task, err := loop.CreateTask("Read example.com.", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	started := time.Now()
	if err := loop.Run(ctx, task.ID); err != nil {
		t.Errorf("the loop stopped with: %v", err)
	}
	t.Logf("the task ran for %s", time.Since(started).Round(time.Second))

	thread, err := loop.Thread(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Steps) != 1 {
		t.Fatalf("steps = %d", len(thread.Steps))
	}
	step := thread.Steps[0]
	t.Logf("step %s: %s — %s", step.ID, step.Status, step.Summary)
	if live, _ := step.Meta["liveView"].(string); live != "" {
		t.Logf("live view: %s", live)
	}
	if session, _ := step.Meta["kernelSession"].(string); session == "" {
		t.Error("the step did not record Kernel's own session id")
	} else {
		t.Logf("kernel session: %s", session)
	}
	if step.Status != store.StepDone {
		t.Fatalf("step = %s: %s", step.Status, step.Summary)
	}

	turns, err := turnlog.Read(dir, step.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	navigate := turnlog.Turn{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindAction && turn.ToolName == "browser_navigate" {
			navigate = turn
		}
		if turn.ToolName == runner.SnapshotTool {
			t.Errorf("the worker called %s itself; it is withheld", turn.ToolName)
		}
	}
	if navigate.ToolOutput == "" {
		t.Fatal("the navigation is not on the record")
	}
	t.Logf("the navigation's output (%d chars):\n%s", len(navigate.ToolOutput),
		firstChars(navigate.ToolOutput, 1500))
	for _, want := range []string{"<snapshot ", "Example Domain", "[ref=", "[screenshot "} {
		if !strings.Contains(navigate.ToolOutput, want) {
			t.Errorf("the navigation's output does not carry %q", want)
		}
	}
	if navigate.Screenshot == "" {
		t.Error("no screenshot was taken of what the action did")
	}
	if _, n := turnlog.LastShot(dir, task.ID, step.ID); n < 1 {
		t.Error("no screenshot reached disk")
	}

	last := ""
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			last = turn.Prompt
		}
	}
	if !strings.Contains(last, "<call_output") || !strings.Contains(last, "Example Domain") {
		t.Errorf("the finishing turn's conversation did not carry the page:\n%s",
			firstChars(last, 1500))
	}
}

func firstChars(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "…"
}
