package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/trips"
)

func runCodeTools() []mcp.Tool {
	return append(append([]mcp.Tool(nil), browser.DefaultFakeTools...),
		mcp.Tool{Name: RunCodeTool, Description: "Run a Playwright code snippet.",
			InputSchema: json.RawMessage(`{"type":"object",
				"properties":{"code":{"type":"string"}}}`)})
}

type hands struct {
	tools *browserTools
	fake  *browser.Fake
	ran   []string

	answer func(code string) (mcp.CallResult, error)
}

func handsOn(t *testing.T) *hands {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	task, err := db.CreateTask("book the room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book", Brief: "book it",
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := browser.NewFake()
	fake.ToolList = runCodeTools()
	session, err := fake.Open(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	h := &hands{fake: fake}
	fake.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		if name != RunCodeTool {
			return mcp.CallResult{Text: "ok"}, nil
		}
		code, _ := args["code"].(string)

		if trips.IsCapture(code) {
			return mcp.CallResult{Text: "{}"}, nil
		}
		h.ran = append(h.ran, code)
		if h.answer != nil {
			return h.answer(code)
		}
		return mcp.CallResult{Text: "done"}, nil
	}
	runner := &Runner{Store: db, Browser: fake}
	h.tools = &browserTools{
		runner: runner, caller: &Caller{Store: db, LogPath: "tasks/t1/steps/s1.jsonl"},
		eventIDs: ids(task.ID, step.ID), task: task, step: step,
		session: session, toolbox: toolbox,
	}
	return h
}

func (h *hands) call(t *testing.T, name, arguments string) string {
	t.Helper()
	out, _, handled := h.tools.locator(t.Context(),
		model.FunctionCall{Name: name, Arguments: json.RawMessage(arguments)})
	if !handled {
		t.Fatalf("%s was not one of the worker's own tools", name)
	}
	return out.Output
}

func TestEachHandIsOneFixedTemplate(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, args, want string

		keyboard bool
	}{
		"click": {tool: schema.LocatorClick,
			args: `{"role":"button","name":"Book Now","nth":null}`,
			want: `const find = page => page.getByRole("button", { name: "Book Now", ` +
				`exact: false }); const act = async l => { /* errata: acting */ try { ` +
				`await l.click({ timeout: 5000 }); return 'done';`},
		"the second of several": {tool: schema.LocatorClick,
			args: `{"role":"button","name":"Book Now","nth":2}`,
			want: `page.getByRole("button", { name: "Book Now", exact: false }).nth(2);`},
		"fill": {tool: schema.LocatorFill, args: `{"label":"Email","text":"a@b.test"}`,
			want: `page.getByLabel("Email"); const act = async l => { /* errata: acting */ ` +
				`try { await l.fill("a@b.test", { timeout: 5000 });`},
		"select": {tool: schema.LocatorSelect, args: `{"label":"Room","option":"Twin"}`,
			want: `page.getByLabel("Room"); const act = async l => { /* errata: acting */ ` +
				`try { await l.selectOption({ label: "Twin" }, { timeout: 5000 });`},
		"check": {tool: schema.LocatorCheck, args: `{"label":"I agree"}`,
			want: `page.getByLabel("I agree"); const act = async l => { /* errata: acting */ ` +
				`try { await l.check({ timeout: 5000 });`},
		"unticking": {tool: schema.LocatorCheck, args: `{"label":"Send me offers","to":false}`,
			want: `page.getByLabel("Send me offers"); const act = async l => { ` +
				`/* errata: acting */ try { await l.uncheck({ timeout: 5000 });`},
		"press": {tool: schema.LocatorPress, args: `{"key":"Enter"}`,
			want: `await page.keyboard.press("Enter")`, keyboard: true},
		"look at one thing": {tool: schema.LookTool, args: `{"role":"heading","name":"Total"}`,
			want: `page.getByRole("heading", { name: "Total", exact: false }); ` +
				`const act = async l => { return await l.innerText();`},

		"a name with a quote in it": {tool: schema.LocatorClick,
			args: `{"role":"button","name":"Book \"Deluxe\" now","nth":null}`,
			want: `{ name: "Book \"Deluxe\" now", exact: false }`},
	} {
		t.Run(name, func(t *testing.T) {
			h := handsOn(t)
			h.call(t, tc.tool, tc.args)
			if len(h.ran) != 1 {
				t.Fatalf("locators run = %v", h.ran)
			}
			if !strings.Contains(h.ran[0], tc.want) {
				t.Errorf("the code = %s\n     want it to carry %s", h.ran[0], tc.want)
			}

			if looked := strings.Contains(h.ran[0], "page.frames()"); looked == tc.keyboard {
				t.Errorf("looked through the frames = %v, on %s", looked, tc.tool)
			}
		})
	}
}

func TestAControlInAFrameIsFoundAndTheLineSaysWhichFrame(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		if !strings.Contains(code, "page.frames()") {
			t.Errorf("the template did not look in the frames: %s", code)
		}
		return mcp.CallResult{Text: `### Result` + "\n" +
			`{"errata":true,"frame":"auth.hostelworld.com","value":"done"}`}, nil
	}
	output := h.call(t, schema.LocatorClick,
		`{"role":"button","name":"Continue with Email","nth":null}`)
	want := `clicked "Continue with Email" button (1 match, in frame auth.hostelworld.com)`
	if !strings.Contains(output, want) {
		t.Errorf("the output does not say where it clicked:\n%s", output)
	}
}

func TestTheSameNameInTwoFramesIsSaidAsAnAmbiguity(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true, Text: "Error: several frames match: " +
			"auth.hostelworld.com (1), book.hostelworld.com (2)"}, nil
	}
	output := h.call(t, schema.LocatorClick,
		`{"role":"button","name":"Continue with Email","nth":null}`)
	for _, want := range []string{
		`"Continue with Email" button is in more than one frame of this page`,
		"auth.hostelworld.com (1), book.hostelworld.com (2)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, output)
		}
	}

	if len(h.ran) != 1 {
		t.Errorf("it ran %d locators: %v", len(h.ran), h.ran)
	}
}

func TestAClickThatMissesIsSaidOnceAndNotGuessedAtAgain(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		if strings.Contains(code, "getByRole") {
			return mcp.CallResult{IsError: true, Text: "Error: " + browser.MissingMarker}, nil
		}
		return mcp.CallResult{
			Text: `{"errata":true,"frame":"auth.hostelworld.com","value":"done"}`}, nil
	}
	output := h.call(t, schema.LocatorClick,
		`{"role":"button","name":"Continue with Email","nth":null}`)
	if len(h.ran) != 1 {
		t.Fatalf("it tried %d ways: %v", len(h.ran), h.ran)
	}
	if !strings.Contains(output,
		`nothing on this page or in any of its frames is "Continue with Email" button`) {
		t.Errorf("the output = %s", output)
	}
}

func TestFillNamesTheFieldTheModelNamedAndNoOther(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		if strings.Contains(code, "getByLabel") {
			return mcp.CallResult{Text: "done"}, nil
		}
		return mcp.CallResult{IsError: true, Text: "Error: " + browser.MissingMarker}, nil
	}
	output := h.call(t, schema.LocatorFill, `{"label":"Card number","text":"4242"}`)
	if len(h.ran) != 1 {
		t.Fatalf("it tried %d ways: %v", len(h.ran), h.ran)
	}
	if !strings.Contains(h.ran[0], "getByLabel") {
		t.Errorf("the one attempt = %s", h.ran[0])
	}
	if !strings.Contains(output, `filled the "Card number" field (1 match)`) {
		t.Errorf("the output does not say what it did:\n%s", output)
	}
}

func TestANameThatMatchesSeveralSaysHowManyAndWhich(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		if strings.Contains(code, "innerText()).trim()") {
			return mcp.CallResult{Text: `{"count":3,"names":["Book Now — $118.09",` +
				`"Book Now — $126.50","Book Now — $141.00"]}`}, nil
		}
		return mcp.CallResult{IsError: true, Text: "Error: strict mode violation: " +
			`getByRole('button', { name: 'Book Now' }) resolved to 3 elements`}, nil
	}
	output := h.call(t, schema.LocatorClick, `{"role":"button","name":"Book Now","nth":null}`)
	for _, want := range []string{
		`"Book Now" button matches more than one thing on the page (3 matches)`,
		"0. Book Now — $118.09",
		"2. Book Now — $141.00",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, output)
		}
	}
}

func TestAControlThatIsNotThereIsSaidPlainly(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		return mcp.CallResult{IsError: true, Text: "Error: " + browser.MissingMarker}, nil
	}
	output := h.call(t, schema.LocatorClick, `{"role":"button","name":"Pay now","nth":null}`)
	if !strings.Contains(output,
		`nothing on this page or in any of its frames is "Pay now" button`) {
		t.Errorf("the output = %s", output)
	}

	if len(h.ran) != 1 {
		t.Errorf("it tried %d ways: %v", len(h.ran), h.ran)
	}

	if strings.Contains(output, "Read the page") {
		t.Errorf("the refusal still tells the worker what to do:\n%s", output)
	}

	if strings.Contains(output, "Call log") {
		t.Errorf("the driver's internals reached the worker:\n%s", output)
	}
}

func TestTheRefTakingToolsAreNotOfferedBesideTheLocatorOnes(t *testing.T) {
	withCode := offeredTools(runCodeTools())
	for _, tool := range withCode {
		if ToolsByRef[tool.Name] {
			t.Errorf("%s was offered beside the locator tools", tool.Name)
		}
	}
	if !named(withCode, "browser_navigate") {
		t.Error("navigate was withheld, and it takes no ref")
	}

	withoutCode := offeredTools(browser.DefaultFakeTools)
	if !named(withoutCode, "browser_click") {
		t.Error("a driver that cannot run locators lost its click")
	}
}

func TestTheWithheldToolsAreWithheldWhateverTheDriverReports(t *testing.T) {
	reported := runCodeTools()
	for _, name := range append(withheldNames(), "browser_mouse_click_xy") {
		reported = append(reported, mcp.Tool{Name: name, Description: name,
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)})
	}
	for _, tool := range offeredTools(reported) {
		if Withheld(tool.Name) {
			t.Errorf("%s was offered to a worker", tool.Name)
		}
	}
	if !Withheld("browser_resize") {
		t.Error("browser_resize is offered, so a next call can name it too")
	}

	if !Withheld("browser_mouse_move_xy") {
		t.Error("a mouse tool the sidecar has not shipped yet would be offered")
	}
}

func withheldNames() []string {
	out := make([]string, 0, len(ToolsWithheld))
	for name := range ToolsWithheld {
		out = append(out, name)
	}
	return out
}

func TestTheDriverToolsAWorkerIsLeftWith(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "model", "testdata", "playwright-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reported []mcp.Tool
	if err := json.Unmarshal(raw, &reported); err != nil {
		t.Fatal(err)
	}
	if !named(reported, RunCodeTool) {
		t.Fatal("the sidecar's own report no longer offers code execution")
	}
	got := []string{}
	for _, tool := range offeredTools(reported) {
		got = append(got, tool.Name)
	}
	sort.Strings(got)
	want := []string{

		"browser_navigate", "browser_navigate_back", "browser_tabs",
		"browser_wait_for", "browser_take_screenshot",

		"browser_handle_dialog", "browser_file_upload", "browser_drag",
	}
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the worker's driver tools are\n%v\nand should be\n%v", got, want)
	}
}

func TestTheLocatorSchemasAreStrict(t *testing.T) {
	for _, def := range schema.LocatorDefs() {
		var before any
		if err := json.Unmarshal(def.Parameters, &before); err != nil {
			t.Fatalf("%s: %v", def.Name, err)
		}
		var after any
		if err := json.Unmarshal(model.Strictify(def.Parameters), &after); err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(before)
		b, _ := json.Marshal(after)
		if string(a) != string(b) {
			t.Errorf("%s is not already strict:\n%s\n---\n%s", def.Name, a, b)
		}
	}
}

func TestTypeSendsTheWholeStringAtOnce(t *testing.T) {
	h := handsOn(t)
	const reference = "328739-555000680"
	output := h.call(t, schema.LocatorType, `{"text":"`+reference+`"}`)

	if len(h.ran) != 1 {
		t.Fatalf("it ran %d snippets for one string: %v", len(h.ran), h.ran)
	}
	if !strings.Contains(h.ran[0], "page.keyboard.type(") ||
		!strings.Contains(h.ran[0], reference) {
		t.Errorf("the snippet = %q", h.ran[0])
	}
	if !strings.Contains(output, "typed 16 characters into the focused field") {
		t.Errorf("type answered with:\n%s", output)
	}
}

func TestTwoFieldsWithTheSameLabelAreNotGuessedAt(t *testing.T) {
	h := handsOn(t)
	h.answer = func(code string) (mcp.CallResult, error) {
		if strings.Contains(code, "innerText()).trim()") {
			return mcp.CallResult{Text: `{"count":2,"names":["277119-","302094-"]}`}, nil
		}
		return mcp.CallResult{IsError: true, Text: "Error: strict mode violation: " +
			`getByLabel('Confirmation #') resolved to 2 elements`}, nil
	}
	output := h.call(t, schema.LocatorFill,
		`{"label":"Confirmation #","text":"277119-555000154"}`)

	for _, want := range []string{
		`the "Confirmation #" field matches more than one thing on the page (2 matches)`,
		"0. 277119-", "1. 302094-",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "Call it again") || strings.Contains(output, "Add `nth`") {
		t.Errorf("the ambiguity still tells the worker what to do:\n%s", output)
	}
}

func TestEveryHandMakesOneIdentification(t *testing.T) {
	for _, hand := range []struct{ name, arguments, want string }{
		{schema.LocatorClick, `{"role":"button","name":"Save","nth":null}`, "getByRole"},
		{schema.LocatorFill, `{"label":"Save","text":"x"}`, "getByLabel"},
		{schema.LocatorSelect, `{"label":"Save","option":"Yes"}`, "getByLabel"},
		{schema.LocatorCheck, `{"label":"Save"}`, "getByLabel"},
		{schema.LocatorCheck, `{"label":"Save","to":false}`, "getByLabel"},
		{schema.LookTool, `{"role":"heading","name":"Total"}`, "getByRole"},
		{schema.LocatorClick, `{"name":"Save","nth":null,"at":"id=save"}`, `[id=\"save\"]`},
		{schema.LocatorFill, `{"label":"Save","text":"x","at":"name=save"}`, `[name=\"save\"]`},
	} {
		attempts, refusal := locatorAttempts(model.FunctionCall{
			Name: hand.name, Arguments: json.RawMessage(hand.arguments),
		})
		if refusal != "" {
			t.Fatalf("%s was refused: %s", hand.name, refusal)
		}
		if len(attempts) != 1 {
			t.Fatalf("%s has %d attempts: %+v", hand.name, len(attempts), attempts)
		}
		if !strings.Contains(attempts[0].expr, hand.want) {
			t.Errorf("%s identified by %s, want %s", hand.name, attempts[0].expr, hand.want)
		}
	}
}

func TestCheckSetsTheStateItIsToldTo(t *testing.T) {
	for name, tc := range map[string]struct {
		args, code, said string
	}{
		"ticking": {args: `{"label":"I agree"}`, code: ".check(", said: `ticked "I agree"`},
		"ticking, said out loud": {args: `{"label":"I agree","to":true}`,
			code: ".check(", said: `ticked "I agree"`},
		"unticking": {args: `{"label":"Send me offers","to":false}`,
			code: ".uncheck(", said: `unticked "Send me offers"`},
	} {
		t.Run(name, func(t *testing.T) {
			h := handsOn(t)
			h.answer = func(string) (mcp.CallResult, error) {
				return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"done"}`}, nil
			}
			output := h.call(t, schema.LocatorCheck, tc.args)
			if len(h.ran) != 1 || !strings.Contains(h.ran[0], tc.code) {
				t.Fatalf("the code that ran is %v\n     want it to carry %s", h.ran, tc.code)
			}
			if !strings.Contains(output, tc.said) {
				t.Errorf("the worker was told:\n%s\n     want it to say %s", output, tc.said)
			}
		})
	}
}

func TestTheRemovedHandsAreNotTools(t *testing.T) {
	for _, name := range []string{"uncheck", "text_of", "browser_find"} {
		if schema.IsLocatorTool(name) {
			t.Errorf("%s is still one of the worker's hands", name)
		}
	}
}
