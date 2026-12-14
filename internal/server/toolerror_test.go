package server

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const plainBrief = "get the supplier order ready and stop at the button"

const rawTimeout = "### Error\nTimeoutError: browserBackend.callTool: Timeout 5000ms exceeded.\n" +
	"Call log:\n\x1b[2m  - waiting for locator('aria-ref=e4')\x1b[22m\n" +
	"\x1b[2m    - locator resolved to <button>Place order</button>\x1b[22m\n" +
	"\x1b[2m      - element is visible, enabled and stable\x1b[22m\n"

func TestAFailedActionIsOnePlainLineAndTheRawTextIsKept(t *testing.T) {

	c := newClient(t, append(append(spawns("The supplier order", plainBrief),
		model.MockRule{When: "<brief>\nThe supplier order", Unless: `name="browser_open"`,
			Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/order", "why": "the order form"}`)},
		model.MockRule{When: `name="browser_open"`, Unless: `name="browser_click"`,
			Call: model.Calls("browser_click", `{"target":"e4","element":"Place order button"}`)},
		model.MockRule{When: `name="browser_click"`, Reply: "The order form is filled in and the quantity is set."},
	), dismisses("parked acts=")...)...)
	fake := browser.NewFake()
	fake.Answer = func(name string, _ map[string]any) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true, Text: rawTimeout}, nil
	}
	c.core.Runner.Browser = fake

	task := c.ingest(plainBrief)
	thread := c.waitFor(task.ID, "the worker to finish", func(th core.Thread) bool {
		return hiredOne(th, store.StepDone)
	})
	step := hired(t, thread)

	action := turnlog.Turn{}
	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Kind == turnlog.KindAction {
			action = turn
		}
	}
	if action.ToolName != "browser_click" {
		t.Fatalf("no browser action on the record: %+v", action)
	}

	want := `the click timed out after 5s; the driver's log says ` +
		`"locator resolved to <button>Place order</button>"`

	said := strings.SplitN(action.ToolOutput, "\n", 2)
	if len(said) != 2 || !strings.HasPrefix(said[0], "Tab 1 of 1: ") ||
		!strings.HasPrefix(said[1], want) {
		t.Errorf("the worker was shown:\n%q\nwant a tab line and then:\n%q",
			action.ToolOutput, want)
	}

	if !strings.Contains(action.ToolOutput, "<snapshot") ||
		!strings.Contains(action.ToolOutput, "[screenshot ") {
		t.Errorf("the plain line replaced the page as well as the error: %q", action.ToolOutput)
	}

	if !strings.Contains(action.ToolOutputRaw, "TimeoutError") ||
		!strings.Contains(action.ToolOutputRaw, "Call log") {
		t.Errorf("the raw error is not on the record: %q", action.ToolOutputRaw)
	}
	if strings.Contains(action.ToolOutput, "Call log") ||
		strings.Contains(action.ToolOutput, "\x1b") {
		t.Errorf("the driver's own text reached the model: %q", action.ToolOutput)
	}
}
