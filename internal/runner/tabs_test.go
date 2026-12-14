package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
)

const onePage = `- Page URL: https://supplier.example/order
- Page Title: FW-220 — order
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - button "Place order" [ref=e4]
` + "```"

const twoTabs = `### Open tabs
- 0: [FW-220 — order](https://supplier.example/order)
- 1: (current) [Delivery and returns](https://supplier.example/help/delivery?from=order)
### Page
- Page URL: https://supplier.example/help/delivery?from=order
- Page Title: Delivery and returns
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - heading "Delivery and returns" [level=1] [ref=e2]
` + "```"

const backToTheOrder = `### Open tabs
- 0: (current) [FW-220 — order](https://supplier.example/order)
- 1: [Delivery and returns](https://supplier.example/help/delivery?from=order)
### Page
- Page URL: https://supplier.example/order
- Page Title: FW-220 — order
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - button "Place order" [ref=e4]
` + "```"

func acted(t *testing.T, h *hands, name string) string {
	t.Helper()
	out, _, failure := h.tools.run(t.Context(),
		model.FunctionCall{Name: name, Arguments: json.RawMessage(`{}`)})
	if failure != nil {
		t.Fatalf("%s failed the step: %+v", name, failure)
	}
	return out.Output
}

func toldFirst(output string) string {
	return strings.SplitN(output, "\n", 2)[0]
}

func TestEveryBrowserActionSaysWhichTabItIsOn(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{onePage, twoTabs, backToTheOrder}

	first := acted(t, h, "browser_navigate")
	if want := "Tab 1 of 1: FW-220 — order — supplier.example/order"; toldFirst(first) != want {
		t.Errorf("the action began with %q, want %q", toldFirst(first), want)
	}

	opened := acted(t, h, "browser_navigate")
	want := "Tab 2 of 2: Delivery and returns — supplier.example/help/delivery " +
		"(a new tab opened; you are on it now)"
	if toldFirst(opened) != want {
		t.Errorf("the action began with %q, want %q", toldFirst(opened), want)
	}

	if strings.Contains(opened, prompts.TabsBlock) {
		t.Errorf("the tab list is still in the body of the snapshot:\n%s", opened)
	}
	if !strings.Contains(opened, `heading "Delivery and returns"`) {
		t.Errorf("the page itself was cut with the tab list:\n%s", opened)
	}

	back := acted(t, h, "browser_navigate")
	want = "Tab 1 of 2: FW-220 — order — supplier.example/order (you switched tabs)"
	if toldFirst(back) != want {
		t.Errorf("the action began with %q, want %q", toldFirst(back), want)
	}
}

func TestLookBeginsWithTheTabItIsOn(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{twoTabs}
	acted(t, h, "browser_navigate")

	h.answer = func(string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: envelope(probeResult{
			URL: "https://supplier.example/help/delivery", Title: "Delivery and returns",
		})}, nil
	}
	out, _, failure := h.tools.run(t.Context(),
		model.FunctionCall{Name: schema.LookTool, Arguments: json.RawMessage(`{}`)})
	if failure != nil {
		t.Fatalf("look failed the step: %+v", failure)
	}
	want := "Tab 2 of 2: Delivery and returns — supplier.example/help/delivery"
	if toldFirst(out.Output) != want {
		t.Errorf("look began with %q, want %q", toldFirst(out.Output), want)
	}
}

const twoTabsList = `### Open tabs
- 0: [FW-220 — order](https://supplier.example/order)
- 1: (current) [Delivery and returns](https://supplier.example/help/delivery)`

const oneTabList = `### Open tabs
- 0: (current) [FW-220 — order](https://supplier.example/order)`

func driving(h *hands, list string) *[]string {
	asked := &[]string{}
	h.fake.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		if name != TabsTool {
			return mcp.CallResult{Text: "ok"}, nil
		}
		action, _ := args["action"].(string)
		*asked = append(*asked, action)
		if action == tabsList {
			return mcp.CallResult{Text: list}, nil
		}
		return mcp.CallResult{Text: "### Result\nok"}, nil
	}
	return asked
}

func TestCloseTabClosesTheCurrentTabAndGoesBack(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{twoTabs, onePage}
	acted(t, h, "browser_navigate")
	asked := driving(h, twoTabsList)

	out, _, failure := h.tools.run(t.Context(),
		model.FunctionCall{Name: schema.CloseTabTool, Arguments: json.RawMessage(`{}`)})
	if failure != nil {
		t.Fatalf("close_tab failed the step: %+v", failure)
	}
	if want := []string{tabsList, tabsClose, tabsSelect}; !sameWords(*asked, want) {
		t.Errorf("the driver was asked for %v, want %v", *asked, want)
	}

	if !hasCall(h, `browser_tabs {"action":"select","index":0}`) {
		t.Errorf("it did not go back to the tab before it: %v",
			h.tools.session.(*browser.FakeSession).Calls())
	}
	want := "Tab 1 of 1: FW-220 — order — supplier.example/order (you switched tabs)"
	if toldFirst(out.Output) != want {
		t.Errorf("close_tab answered with %q, want it to begin %q", toldFirst(out.Output), want)
	}
	if !strings.Contains(out.Output, "closed the tab you were on") {
		t.Errorf("it did not say what it did:\n%s", out.Output)
	}
}

func TestCloseTabRefusesTheLastTab(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{onePage}
	asked := driving(h, oneTabList)

	out, _, failure := h.tools.run(t.Context(),
		model.FunctionCall{Name: schema.CloseTabTool, Arguments: json.RawMessage(`{}`)})
	if failure != nil {
		t.Fatalf("close_tab failed the step: %+v", failure)
	}
	if want := []string{tabsList}; !sameWords(*asked, want) {
		t.Errorf("the driver was asked for %v, want it to have closed nothing", *asked)
	}
	if !strings.Contains(out.Output, "there is only one tab open") {
		t.Errorf("close_tab did not say why it refused:\n%s", out.Output)
	}
}

func sameWords(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func hasCall(h *hands, want string) bool {
	for _, call := range h.tools.session.(*browser.FakeSession).Calls() {
		if call == want {
			return true
		}
	}
	return false
}

func TestAFreshSessionIsLeftWithOneTabOnTheStartPage(t *testing.T) {
	h := handsOn(t)
	asked := driving(h, twoTabsList)

	page := h.tools.runner.startPage()
	if !strings.Contains(page, "/home/") {
		t.Fatalf("the start page is %q, and it should be this server's homepage", page)
	}
	h.tools.runner.startTabs(t.Context(), h.tools.toolbox, h.tools.eventIDs, page)

	if want := []string{tabsList, tabsClose, tabsSelect}; !sameWords(*asked, want) {
		t.Errorf("the driver was asked for %v, want %v", *asked, want)
	}

	if !hasCall(h, `browser_tabs {"action":"close","index":1}`) ||
		!hasCall(h, `browser_navigate {"url":"`+page+`"}`) {
		t.Errorf("the session was not cleared: %v",
			h.tools.session.(*browser.FakeSession).Calls())
	}

	events, err := h.tools.runner.Store.EventsOfType(EventTabsCleared, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), `"n":1`) {
		t.Errorf("events = %+v", events)
	}
}

func TestASessionWithOneTabIsJustPutOnTheStartPage(t *testing.T) {
	h := handsOn(t)
	asked := driving(h, oneTabList)

	page := h.tools.runner.startPage()
	h.tools.runner.startTabs(t.Context(), h.tools.toolbox, h.tools.eventIDs, page)

	if want := []string{tabsList}; !sameWords(*asked, want) {
		t.Errorf("the driver was asked for %v, want it to have closed nothing", *asked)
	}
	if !hasCall(h, `browser_navigate {"url":"`+page+`"}`) {
		t.Errorf("the one tab was not put on the start page: %v",
			h.tools.session.(*browser.FakeSession).Calls())
	}
	events, err := h.tools.runner.Store.EventsOfType(EventTabsCleared, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Errorf("events = %+v, want none: no tab was inherited", events)
	}
}

func TestANullArgumentIsNotForwardedToTheSidecar(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{onePage}

	if _, _, failure := h.tools.run(t.Context(), model.FunctionCall{
		ID: "c9", Name: "browser_tabs",
		Arguments: json.RawMessage(`{"action":"list","index":null,"url":null}`),
	}); failure != nil {
		t.Fatalf("the call failed the step: %+v", failure)
	}
	if !hasCall(h, `browser_tabs {"action":"list"}`) {
		t.Errorf("the nulls were forwarded: %v",
			h.tools.session.(*browser.FakeSession).Calls())
	}
}

func TestANullNthMeansNoNth(t *testing.T) {
	attempts, refusal := locatorAttempts(model.FunctionCall{
		Name:      schema.LocatorClick,
		Arguments: json.RawMessage(`{"role":"button","name":"Book Now","nth":null}`),
	})
	if refusal != "" {
		t.Fatalf("click was refused: %s", refusal)
	}
	if len(attempts) == 0 || strings.Contains(attempts[0].expr, ".nth(") {
		t.Errorf("the locator = %q", attempts[0].expr)
	}
}

func urlOf(args map[string]any) string {
	url, _ := args["url"].(string)
	return url
}
