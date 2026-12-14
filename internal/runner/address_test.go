package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
)

const nameless = `- Page URL: https://wanderlog.example/plan
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - text: Confirmation #
  - textbox [active] [ref=e2]: 277119-
  - text: Notes
  - textbox [ref=e3]
  - button "Save" [ref=e4]
` + "```"

func TestTheTreeShowsTheAddressOfEveryControlThatHasOne(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.fake.Addresses = map[string]browser.FakeAddress{
		"e2": {Name: "lodging[0][confirmation]"},
		"e3": {Name: "lodging[0][notes]", TestID: "notes"},
		"e4": {ID: "save", Name: "save"},
	}
	output := h.call(t, schema.LocatorPress, `{"key":"Tab"}`)
	for _, want := range []string{
		`- textbox [active] [ref=e2] [name="lodging[0][confirmation]"]: 277119-`,
		`- textbox [ref=e3] [name="lodging[0][notes]"]`,
		`- button "Save" [ref=e4] [id=save]`,
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the tree does not carry %s:\n%s", want, output)
		}
	}

	if strings.Contains(output, `[ref=e4] [id=save] [name=`) {
		t.Errorf("a line carries two addresses:\n%s", output)
	}
	if !strings.Contains(output, "- text: Confirmation #") {
		t.Errorf("the tree was rewritten around the caption:\n%s", output)
	}
}

func TestTheAnnotationIsOneRoundtripAndItsCostIsRecorded(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.fake.Addresses = map[string]browser.FakeAddress{
		"e2": {Name: "lodging[0][confirmation]"},
		"e4": {ID: "save"},
	}
	h.call(t, schema.LocatorPress, `{"key":"Tab"}`)

	probes := 0
	for _, call := range h.fake.Sessions()[0].Calls() {
		if browser.IsAddressProbe(call) {
			probes++
		}
	}
	if probes != 1 {
		t.Errorf("the annotation took %d roundtrips, not one", probes)
	}
	said := lastPayload(t, h, EventBrowserAddressed)
	if said == nil {
		t.Fatal("nothing on the record says what the annotation cost")
	}
	if said["refs"] != float64(4) || said["found"] != float64(2) {
		t.Errorf("browser.addressed = %v, want 4 refs and 2 found", said)
	}
	if _, timed := said["ms"]; !timed {
		t.Errorf("browser.addressed does not say what it took: %v", said)
	}
}

func TestAnAnnotationThatFailsStillHandsThePageOver(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.fake.AddressErr = errNoCodeExecution
	output := h.call(t, schema.LocatorPress, `{"key":"Tab"}`)
	if !strings.Contains(output, `pressed "Tab"`) {
		t.Errorf("the action did not land:\n%s", output)
	}
	if !strings.Contains(output, "- textbox [active] [ref=e2]: 277119-") {
		t.Errorf("the tree did not go out unannotated:\n%s", output)
	}
	said := lastPayload(t, h, EventBrowserAddressed)
	if said["error"] == "" || said["error"] == nil {
		t.Errorf("the record does not say the annotation failed: %v", said)
	}
	if said["found"] != float64(0) {
		t.Errorf("browser.addressed = %v", said)
	}
}

func TestAFieldWithAnAddressAndNoNameIsFilled(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	output := h.call(t, schema.LocatorFill,
		`{"label":"Confirmation #","text":"277119-555000198",`+
			`"at":"name=\"lodging[0][confirmation]\""}`)
	if len(h.ran) != 1 {
		t.Fatalf("it tried %d ways, and the address is one: %v", len(h.ran), h.ran)
	}
	for _, want := range []string{
		`page.locator("[name=\"lodging[0][confirmation]\"]")`,
		`await l.fill("277119-555000198", { timeout: 5000 })`,

		browser.GuardMarker + `"Confirmation #" */`,
		`l.and(root.getByRole("textbox", { name: /./ }))`,
	} {
		if !strings.Contains(h.ran[0], want) {
			t.Errorf("the template does not carry %s:\n%s", want, h.ran[0])
		}
	}
	if !strings.Contains(output,
		`filled the "Confirmation #" field (1 match, at name="lodging[0][confirmation]")`) {
		t.Errorf("the line does not say it went by the address:\n%s", output)
	}

	result := lastPayload(t, h, EventBrowserResult)
	if result["foundBy"] != parse.AddressName {
		t.Errorf("browser.result = %v", result)
	}
	if intent := lastPayload(t, h, EventBrowserIntent); intent["at"] == nil {
		t.Errorf("browser.intent does not carry the address: %v", intent)
	}
}

func TestAnAddressThatPointsAtAnotherControlDoesNothing(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.fake.Addresses = map[string]browser.FakeAddress{}
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true,
			Text: `Error: ` + mismatchMarker + `textbox "Notes"`}, nil
	}
	output := h.call(t, schema.LocatorFill,
		`{"label":"Confirmation #","text":"277119","at":"id=notes"}`)
	if len(h.ran) != 1 {
		t.Fatalf("it went looking for another way: %v", h.ran)
	}
	for _, want := range []string{
		"nothing was done", `id=notes points at textbox "Notes"`,
		`you named "Confirmation #"`,
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the answer does not say %q:\n%s", want, output)
		}
	}
	if result := lastPayload(t, h, EventBrowserResult); result["mismatch"] != `textbox "Notes"` {
		t.Errorf("the record does not keep what it pointed at: %v", result)
	}
}

func TestARefThatDoesNotResolveIsOneSentenceAndNoAlternatives(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true, Text: "Error: " + browser.MissingMarker}, nil
	}
	output := h.call(t, schema.LocatorClick, `{"role":"button","name":"Save","nth":null,"at":"ref=e9"}`)
	if len(h.ran) != 1 {
		t.Fatalf("a stale ref sent it looking under other names: %v", h.ran)
	}
	if !strings.Contains(output, staleRefLine) {
		t.Errorf("the answer does not say the ref is off another page:\n%s", output)
	}
	if strings.Contains(output, "nothing on this page or in any of its frames") {
		t.Errorf("the answer offered the alternatives too:\n%s", output)
	}
}

func TestAnAtThatIsNotAnAddressIsRefused(t *testing.T) {
	h := handsOn(t)
	output := h.call(t, schema.LocatorClick,
		`{"role":"button","name":"Save","nth":null,"at":".save-button"}`)
	if len(h.ran) != 0 {
		t.Errorf("it ran something anyway: %v", h.ran)
	}
	if !strings.Contains(output, "is not an address") {
		t.Errorf("the refusal = %s", output)
	}
}

func TestAnAddressThatIsGoneIsAMissAndNotAGuess(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true, Text: "Error: " + browser.MissingMarker}, nil
	}
	output := h.call(t, schema.LocatorClick,
		`{"role":"button","name":"Save","nth":null,"at":"testid=save"}`)
	if len(h.ran) != 1 {
		t.Fatalf("it went looking under another name: %v", h.ran)
	}
	if !strings.Contains(h.ran[0], `page.getByTestId("save")`) {
		t.Errorf("the address was not what it tried: %s", h.ran[0])
	}
	if !strings.Contains(output,
		`nothing on this page or in any of its frames is "Save" button`) {
		t.Errorf("the line = %s", output)
	}
}

func TestAnAddressWithABracketInItIsQuotedAndStillReadable(t *testing.T) {
	line := Annotate(`- paragraph [ref=e2]: Booked, 1 guest, Standard Single Private.`,
		map[string]address{"e2": {Name: "lodging[0][confirmation]"}})
	if line != `- paragraph [ref=e2] [name="lodging[0][confirmation]"]: `+
		`Booked, 1 guest, Standard Single Private.` {
		t.Fatalf("the line = %s", line)
	}

	long := strings.Repeat("x", AddressChars+1)
	if got := Annotate(`- textbox [ref=e2]`,
		map[string]address{"e2": {ID: long}}); got != `- textbox [ref=e2]` {
		t.Errorf("a %d-character address went on the line: %s", len(long), got)
	}
}

func lastPayload(t *testing.T, h *hands, kind string) map[string]any {
	t.Helper()
	events, err := h.tools.runner.Store.EventsForTask(h.tools.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	for _, event := range events {
		if event.Type != kind {
			continue
		}
		out = map[string]any{}
		if err := json.Unmarshal(event.Payload, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

var errNoCodeExecution = errNoCode{}

type errNoCode struct{}

func (errNoCode) Error() string { return "this driver cannot run Playwright snippets" }

var _ = model.FunctionCall{}

func TestTheAddressesAreFoundInsideTheSidecarsMarkdown(t *testing.T) {
	text := "### Ran Playwright code\n```js\n// probe\n```\n### Result\n```\n{\"e1\":{\"id\":\"card\"},\"e2\":{\"name\":\"guests\"}}\n```\n### Page\n- Page URL: x\n"
	found, err := addressesIn(text)
	if err != nil {
		t.Fatalf("addressesIn: %v", err)
	}
	if found["e1"].ID != "card" || found["e2"].Name != "guests" {
		t.Errorf("found = %+v", found)
	}
	if _, err := addressesIn("### Result\nundefined\n"); err == nil {
		t.Error("no object on any line should be an error")
	}
}

func TestNoGuardedActionEverAsksThePageForASnapshot(t *testing.T) {
	for name, call := range map[string]string{
		"click at a ref":    `{"role":"button","name":"Save","nth":null,"at":"ref=f1e8"}`,
		"click at an id":    `{"role":"button","name":"Save","nth":null,"at":"id=save"}`,
		"fill at a name":    `{"label":"Email","text":"a@b.test","at":"name=email"}`,
		"select at an id":   `{"label":"Room","option":"Twin","at":"id=room"}`,
		"check at a testid": `{"label":"I agree","at":"testid=agree"}`,
		"uncheck at an id":  `{"label":"Offers","at":"id=offers","to":false}`,
		"look at a ref":     `{"role":"heading","name":"Total","at":"e12"}`,
	} {
		tool := schema.LocatorClick
		switch {
		case strings.Contains(call, `"option"`):
			tool = schema.LocatorSelect
		case strings.Contains(call, `"text"`):
			tool = schema.LocatorFill
		case strings.Contains(name, "look"):
			tool = schema.LookTool
		case strings.Contains(name, "check"):
			tool = schema.LocatorCheck
		}
		t.Run(name, func(t *testing.T) {
			h := handsOn(t)
			h.answer = func(code string) (mcp.CallResult, error) {
				return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"done"}`}, nil
			}
			h.call(t, tool, call)
			if len(h.ran) == 0 {
				t.Fatal("nothing ran")
			}
			if strings.Contains(h.ran[0], "ariaSnapshot") {
				t.Errorf("the guard takes a snapshot, which empties the ref map it is "+
					"guarding: %s", h.ran[0])
			}

			if _, guarded := browser.GuardWords(h.ran[0]); !guarded {
				t.Errorf("the addressed attempt is unguarded: %s", h.ran[0])
			}

			for _, want := range []string{"okRole", "hasName", "hit", "l.and("} {
				if !strings.Contains(h.ran[0], want) {
					t.Errorf("the guard does not carry %s: %s", want, h.ran[0])
				}
			}
		})
	}
}

func TestTheGuardRefusesOnlyANamedControlThatDisagrees(t *testing.T) {
	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"done"}`}, nil
	}
	h.call(t, schema.LocatorFill,
		`{"label":"Confirmation #","text":"277119","at":"name=lodging[0][confirmation]"}`)
	if !strings.Contains(h.ran[0], "if (okRole === 1 && hasName === 1 && hit === 0)") {
		t.Errorf("the guard is not a contradiction check: %s", h.ran[0])
	}

	for _, want := range []string{
		`root.getByLabel("Confirmation #")`, `root.getByPlaceholder("Confirmation #")`,
		`root.getByRole("textbox", { name: "Confirmation #", exact: false })`,
	} {
		if !strings.Contains(h.ran[0], want) {
			t.Errorf("the guard does not look for %s: %s", want, h.ran[0])
		}
	}

	h2 := handsOn(t)
	h2.call(t, schema.LocatorClick, `{"role":"","name":"Save","nth":null,"at":"id=save"}`)
	if _, guarded := browser.GuardWords(h2.ran[0]); guarded {
		t.Errorf("a call with no role was guarded anyway: %s", h2.ran[0])
	}
}

func TestABareRefIsARef(t *testing.T) {
	for _, bare := range []string{"e12", "f1e8", "f12e2280"} {
		at, refusal := parse.ParseAddress(bare)
		if refusal != "" {
			t.Errorf("%s = %q", bare, refusal)
			continue
		}
		if at.Kind != parse.AddressRef || at.Value != bare {
			t.Errorf("%s parsed as %v", bare, at)
		}
	}

	for _, no := range []string{".save-button", "#email", "12e4", "form > input"} {
		if _, refusal := parse.ParseAddress(no); refusal == "" {
			t.Errorf("%q was taken for an address", no)
		}
	}

	h := handsOn(t)
	h.fake.Snapshots = []string{nameless}
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"done"}`}, nil
	}
	h.call(t, schema.LocatorClick, `{"role":"button","name":"Save","nth":null,"at":"f1e8"}`)
	if !strings.Contains(h.ran[0], `page.locator("aria-ref=f1e8")`) {
		t.Errorf("a bare ref was not resolved as a ref: %s", h.ran[0])
	}
}

func TestABareIdIsAnId(t *testing.T) {
	for _, bare := range []string{"email-next", "save", "lodging_0", "a.b:c-d", "E2E"} {
		at, refusal := parse.ParseAddress(bare)
		if refusal != "" {
			t.Errorf("%s = %q", bare, refusal)
			continue
		}
		if at.Kind != parse.AddressID || at.Value != bare {
			t.Errorf("%s parsed as %v", bare, at)
		}
	}

	if at, _ := parse.ParseAddress("e12"); at.Kind != parse.AddressRef {
		t.Errorf("e12 parsed as %v, and a bare ref wins wherever both could apply", at)
	}
	if at, _ := parse.ParseAddress("id=e12"); at.Kind != parse.AddressID {
		t.Errorf("id=e12 parsed as %v, and the prefix is how the other one is said", at)
	}

	for _, no := range []string{"Place order", "save button", "email next"} {
		if _, refusal := parse.ParseAddress(no); refusal == "" {
			t.Errorf("%q was taken for an address", no)
		}
	}

	if at, refusal := parse.ParseAddress("   "); refusal != "" || at.Given() {
		t.Errorf("an empty `at` = %v, %q", at, refusal)
	}

	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"done"}`}, nil
	}
	h.call(t, schema.LocatorClick, `{"role":"button","name":"Next","nth":null,"at":"email-next"}`)
	if !strings.Contains(h.ran[0], `page.locator("[id=\"email-next\"]")`) {
		t.Errorf("a bare id was not resolved as an id: %s", h.ran[0])
	}
}

func TestOnlyAnAddressOneControlCarriesGoesOnTheLine(t *testing.T) {
	tree := `- button "1" [ref=e1]
- button "8" [ref=e2]
- button "8" [ref=e3]
- textbox "Guests" [ref=e4]
- button "Confirm Booking" [ref=e5]`
	got := Annotate(tree, map[string]address{
		"e1": {Name: "checkIn"},
		"e2": {Name: "checkIn"},
		"e3": {Name: "checkIn"},
		"e4": {Name: "guests", TestID: "party"},
		"e5": {ID: "confirm", Name: "confirm"},
	})
	if strings.Contains(got, "checkIn") {
		t.Errorf("an address three controls share went on the line:\n%s", got)
	}
	for _, want := range []string{
		`- textbox "Guests" [ref=e4] [name=guests]`,
		`- button "Confirm Booking" [ref=e5] [id=confirm]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the tree does not carry %s:\n%s", want, got)
		}
	}

	twice := Annotate("- button \"A\" [ref=e1]\n- button \"B\" [ref=e2]",
		map[string]address{"e1": {ID: "go"}, "e2": {ID: "go"}})
	if strings.Count(twice, "[id=go]") != 2 {
		t.Errorf("a repeated id was dropped:\n%s", twice)
	}

	shared := Annotate("- button \"A\" [ref=e1]\n- button \"B\" [ref=e2]",
		map[string]address{
			"e1": {TestID: "row", Name: "first"},
			"e2": {TestID: "row"},
		})
	if !strings.Contains(shared, `[ref=e1] [name=first]`) {
		t.Errorf("it did not fall through to the name:\n%s", shared)
	}
	if strings.Contains(shared, `[ref=e2] [`) {
		t.Errorf("a shared testid went on a line with nothing else:\n%s", shared)
	}
}
