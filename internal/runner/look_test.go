package runner

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const hostelworldExpiry = "Are you still there? A selection is held for 15 minutes and then expires. " +
	"Prices may be different when you start again. Try again " +
	"Back to property page"

func envelope(seen probeResult) string {
	body, _ := json.Marshal(seen)
	out, _ := json.Marshal(map[string]any{
		"errata": true, "frame": "", "value": string(body),
	})
	return string(out)
}

func looking(t *testing.T, seen probeResult) (*hands, toolOutput, []model.Item) {
	t.Helper()
	h := handsOn(t)
	h.answer = func(string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: envelope(seen)}, nil
	}
	out, extra, failure := h.tools.run(t.Context(),
		model.FunctionCall{Name: schema.LookTool, Arguments: json.RawMessage(`{}`)})
	if failure != nil {
		t.Fatalf("look failed the step: %+v", failure)
	}
	return h, out, extra
}

func TestLookHandsBackTheScreenAndTheDialogInFrontOfIt(t *testing.T) {
	h, out, extra := looking(t, probeResult{
		Dialog: hostelworldExpiry,
		URL:    "https://hostelworld.example/checkout",
		Title:  "Checkout",
	})

	for _, want := range []string{
		"Are you still there?", `The page is "Checkout" at https://hostelworld.example/checkout.`,
		"[screenshot ",
	} {
		if !strings.Contains(out.Output, want) {
			t.Errorf("look answered without %q:\n%s", want, out.Output)
		}
	}

	if len(extra) != 1 || extra[0].ImageBase64 == "" {
		t.Fatalf("look handed back %d items and no picture", len(extra))
	}
	if extra[0].ImageBase64 != base64.StdEncoding.EncodeToString(browser.OnePixelPNG) ||
		extra[0].ImageMIME != ShotMIME {
		t.Error("the image is not the screenshot that was taken")
	}
	if extra[0].Screenshot == "" || !strings.Contains(extra[0].Text, "<screen at=") {
		t.Errorf("the picture's line does not say where or when it is: %+v", extra[0])
	}

	artifacts, err := h.tools.runner.Store.ListArtifacts(h.tools.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	views := map[string]string{}
	for _, artifact := range artifacts {
		if artifact.Kind != store.KindEvidence {
			t.Fatalf("artifacts = %+v", artifacts)
		}
		view, _ := artifact.Meta["view"].(string)
		views[view] = artifact.ID
		if !strings.Contains(out.Output, artifact.ID) {
			t.Errorf("the answer does not cite %s:\n%s", artifact.ID, out.Output)
		}
	}
	if len(artifacts) != 2 || views["window"] == "" || views["page"] == "" {
		t.Fatalf("look filed %+v, want the window and the whole page", views)
	}
	if !strings.Contains(extra[0].Text, "artifact "+views["window"]) ||
		!strings.Contains(extra[0].Text, "Artifact "+views["page"]+" is the whole page") {
		t.Errorf("the picture's note does not name the window and the page:\n%s", extra[0].Text)
	}

	for _, call := range h.tools.session.(*browser.FakeSession).Calls() {
		if strings.HasPrefix(call, SnapshotTool) {
			t.Errorf("look took a snapshot as well: %v", call)
		}
	}
}

func TestLookOnAPageWithNoDialogSaysSo(t *testing.T) {
	_, out, extra := looking(t, probeResult{URL: "https://supplier.example/order"})
	if !strings.Contains(out.Output, "No dialog is open.") {
		t.Errorf("look answered:\n%s", out.Output)
	}
	if len(extra) != 1 {
		t.Fatalf("the screen did not come back: %d items", len(extra))
	}
}

func TestLookIsAnActionTurnWithItsScreenshot(t *testing.T) {
	h, _, _ := looking(t, probeResult{Dialog: hostelworldExpiry})
	turns, err := turnlog.Read(h.tools.runner.Store.DataDir(), h.tools.caller.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("the step's record has %d turns", len(turns))
	}
	turn := turns[0]
	if turn.Kind != turnlog.KindAction || turn.ToolName != schema.LookTool {
		t.Errorf("the turn is %s/%s", turn.Kind, turn.ToolName)
	}
	if turn.Screenshot == "" {
		t.Error("the turn does not name the picture it produced")
	}
}

func TestLookWithoutCodeExecutionStillHandsBackTheScreen(t *testing.T) {
	h := handsOn(t)
	h.answer = func(string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: "no such tool", IsError: true}, nil
	}
	out, extra, _ := h.tools.run(t.Context(),
		model.FunctionCall{Name: schema.LookTool, Arguments: json.RawMessage(`{}`)})
	if len(extra) != 1 || extra[0].ImageBase64 == "" {
		t.Fatalf("the screen did not come back: %+v", extra)
	}
	if !strings.Contains(out.Output, "could not be read") {
		t.Errorf("it did not say the page could not be asked:\n%s", out.Output)
	}
}

func TestLookIsOfferedToBrowserWorkersAndNotToReaders(t *testing.T) {
	const brief = "check what the order page is showing"
	s := scriptedStep(t, brief,
		model.MockRule{
			When: brief, Unless: `name="look"`, Times: 1,
			Call: model.Calls(schema.LookTool,
				`{"find":null,"role":null,"name":null,"at":null,"whole_page":null}`),
		},
		model.MockRule{
			When:  brief,
			Reply: "Looked at the order page.",
		},
	)
	s.fake.ToolList = runCodeTools()
	s.fake.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		if name != RunCodeTool {
			return mcp.CallResult{Text: "ok"}, nil
		}
		return mcp.CallResult{Text: envelope(probeResult{
			Dialog: hostelworldExpiry, URL: "https://supplier.example/order",
		})}, nil
	}
	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	sets := turnlog.ToolSets(s.dir, s.task.ID, s.step.ID)
	if len(sets) == 0 {
		t.Fatal("the step wrote no tool list")
	}
	if !strings.Contains(string(sets[0].Raw), `"Name": "look"`) {
		t.Errorf("the browser worker was not offered look:\n%s", sets[0].Raw)
	}

	prompt := strings.Join(s.promptsAfter(t, 0), "\n")
	if !strings.Contains(prompt, "Are you still there?") {
		t.Errorf("the worker was not told what dialog is in front of the page:\n%s", prompt)
	}

	for _, def := range schema.Seated(schema.Agent) {
		if def.Name == schema.LookTool {
			t.Error("the main thread is offered look")
		}
	}
	if schema.LookDef().Name != schema.LookTool {
		t.Errorf("the definition is called %q", schema.LookDef().Name)
	}
}

func TestLookSearchesThePageForWords(t *testing.T) {
	h := handsOn(t)
	out, extra, failure := h.tools.run(t.Context(), model.FunctionCall{
		Name: schema.LookTool, Arguments: json.RawMessage(`{"find":"order"}`),
	})
	if failure != nil {
		t.Fatalf("the search failed the step: %+v", failure)
	}
	for _, want := range []string{
		`3 lines on this page say "order"`,
		`button "Place order" [ref=e4]`,
		`Order total: $499.20 for 40 units.`,
	} {
		if !strings.Contains(out.Output, want) {
			t.Errorf("the search answered without %q:\n%s", want, out.Output)
		}
	}

	if strings.Contains(out.Output, "Page URL") {
		t.Errorf("the page's own address was answered as a match:\n%s", out.Output)
	}

	if strings.Contains(out.Output, `textbox "Quantity"`) {
		t.Errorf("a line that does not match was answered:\n%s", out.Output)
	}

	if len(extra) != 0 {
		t.Errorf("the search handed back %d items of conversation", len(extra))
	}
	artifacts, err := h.tools.runner.Store.ListArtifacts(h.tools.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 0 {
		t.Errorf("the search took a screenshot: %+v", artifacts)
	}
}

func TestLookSaysWhenThePageDoesNotSayIt(t *testing.T) {
	h := handsOn(t)
	out, _, failure := h.tools.run(t.Context(), model.FunctionCall{
		Name: schema.LookTool, Arguments: json.RawMessage(`{"find":"Confirm booking"}`),
	})
	if failure != nil {
		t.Fatalf("the search failed the step: %+v", failure)
	}
	if !strings.Contains(out.Output, `Nothing on this page says "Confirm booking"`) {
		t.Errorf("the search answered:\n%s", out.Output)
	}
}

func TestASearchIsNeverTheWholePage(t *testing.T) {
	page := "- Page URL: https://long.example/\n- Page Title: Long\n- Page Snapshot:\n"
	for i := range prompts.FindMatches + 5 {
		page += fmt.Sprintf("- link \"Room %d\" [ref=e%d]\n", i, i)
	}
	h := handsOn(t)
	h.fake.Snapshots = []string{page}
	out, _, failure := h.tools.run(t.Context(), model.FunctionCall{
		Name: schema.LookTool, Arguments: json.RawMessage(`{"find":"Room"}`),
	})
	if failure != nil {
		t.Fatalf("the search failed the step: %+v", failure)
	}
	if got := strings.Count(out.Output, "[ref=e"); got != prompts.FindMatches {
		t.Errorf("%d lines came back, and the limit is %d:\n%s",
			got, prompts.FindMatches, out.Output)
	}
	if !strings.Contains(out.Output, "and 5 more like them") {
		t.Errorf("the answer does not say how many it left out:\n%s", out.Output)
	}
}

func TestACallToAToolThatWasRemovedIsAnsweredNotForwarded(t *testing.T) {
	for _, name := range []string{"text_of", "uncheck", "browser_find"} {
		t.Run(name, func(t *testing.T) {
			h := handsOn(t)
			h.tools.tools = []model.ToolDef{
				schema.LookDef(), {Name: "browser_navigate"}, {Name: schema.LocatorCheck},
			}
			out, _, failure := h.tools.run(t.Context(), model.FunctionCall{
				Name: name, Arguments: json.RawMessage(`{"label":"Send me offers"}`),
			})
			if failure != nil {
				t.Fatalf("the call failed the step: %+v", failure)
			}
			if !strings.Contains(out.Output, tools.NoSuchTool) {
				t.Errorf("the worker was told:\n%s", out.Output)
			}

			if !strings.Contains(out.Output, "look") || !strings.Contains(out.Output, "check") {
				t.Errorf("the answer does not say what it has:\n%s", out.Output)
			}

			if len(h.ran) != 0 {
				t.Errorf("it reached the driver: %v", h.ran)
			}
		})
	}
}

func TestLookWithWholePageHandsBackTheWholePage(t *testing.T) {
	h := handsOn(t)
	h.answer = func(string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: envelope(probeResult{URL: "https://shop.example/receipt"})}, nil
	}
	out, extra, failure := h.tools.run(t.Context(), model.FunctionCall{Name: schema.LookTool,
		Arguments: json.RawMessage(`{"whole_page":true}`)})
	if failure != nil {
		t.Fatalf("look failed the step: %+v", failure)
	}
	artifacts, err := h.tools.runner.Store.ListArtifacts(h.tools.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	page := ""
	for _, artifact := range artifacts {
		if view, _ := artifact.Meta["view"].(string); view == ViewPage {
			page = artifact.ID
		}
	}
	if page == "" || !strings.Contains(out.Output, page) {
		t.Fatalf("look filed no whole page it names:\n%s", out.Output)
	}
	if len(extra) != 1 || !strings.Contains(extra[0].Text, "is the whole page, top to bottom") ||
		!strings.Contains(extra[0].Text, "artifact "+page) {
		t.Fatalf("the picture handed back is not said to be the whole page: %+v", extra)
	}
}
