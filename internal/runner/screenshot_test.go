package runner

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

var screenshotTool = mcp.Tool{
	Name: "browser_take_screenshot", Description: "Take a screenshot of the current page.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{
		"filename":{"type":"string","description":"File name to save the screenshot to."},
		"fullPage":{"type":"boolean","description":"Whether to take a full page screenshot."},
		"type":{"type":"string","enum":["png","jpeg"]}},"required":["filename","type"]}`),
}

func TestTheFileNameArgumentIsNotOffered(t *testing.T) {
	offered := offeredTools([]mcp.Tool{screenshotTool})
	if len(offered) != 1 {
		t.Fatalf("offered = %d tools", len(offered))
	}
	var shape struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(offered[0].InputSchema, &shape); err != nil {
		t.Fatal(err)
	}
	if _, named := shape.Properties[FileArgument]; named {
		t.Errorf("the model is still offered a %s: %s", FileArgument, offered[0].InputSchema)
	}
	for _, name := range shape.Required {
		if name == FileArgument {
			t.Errorf("the schema still requires a %s: %s", FileArgument, offered[0].InputSchema)
		}
	}

	if len(shape.Properties) != 2 || shape.Properties["fullPage"] == nil {
		t.Errorf("the schema lost more than the file name: %s", offered[0].InputSchema)
	}

	if defs := schema.BrowserToolDefs(offered); len(defs) != 1 ||
		strings.Contains(string(defs[0].Parameters), FileArgument) {
		t.Errorf("the definition the model is handed still names the file: %+v", defs)
	}
}

func TestAFileNameIsNotPassedToTheDriver(t *testing.T) {
	const brief = "photograph the order page"
	s := scriptedStep(t, brief,
		model.MockRule{
			When: brief, Unless: `name="browser_take_screenshot"`, Times: 1,
			Call: model.Calls("browser_take_screenshot",
				`{"filename":"el-molino-sep-22-no-availability.png","fullPage":true}`),
		},
		model.MockRule{
			When:  brief,
			Reply: "Photographed the order page.",
		},
	)
	s.fake.ToolList = append([]mcp.Tool{screenshotTool}, browser.DefaultFakeTools...)

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	actions := s.fake.Sessions()[0].Actions()
	if len(actions) != 1 || !strings.HasPrefix(actions[0], "browser_take_screenshot ") {
		t.Fatalf("actions = %v", actions)
	}
	if strings.Contains(actions[0], FileArgument) ||
		strings.Contains(actions[0], "el-molino") {
		t.Errorf("the driver was handed the file name after all: %s", actions[0])
	}
	if !strings.Contains(actions[0], "fullPage") {
		t.Errorf("the rest of the call did not survive: %s", actions[0])
	}
}

func TestTheScreenshotTheModelTakesIsTheOneKeptAndShown(t *testing.T) {
	const brief = "show the owner the price lower on the page"
	s := scriptedStep(t, brief,
		model.MockRule{
			When: brief, Unless: `name="browser_take_screenshot"`, Times: 1,
			Call: model.Calls("browser_take_screenshot",
				`{"element":"the price","target":"ref=e4","fullPage":null,"scale":"css","type":null}`),
		},
		model.MockRule{When: "the screenshot this call took", Reply: "Here is the price."},
	)
	s.fake.ToolList = append([]mcp.Tool{screenshotTool}, browser.DefaultFakeTools...)
	asked := append([]byte(nil), browser.OnePixelPNG...)
	asked = append(asked, "the element"...)
	var target any
	s.fake.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		if name != "browser_take_screenshot" {
			return mcp.CallResult{Text: "### Result\nran on the fake browser."}, nil
		}
		target = args["target"]
		return mcp.CallResult{Text: "### Result\n- [Screenshot of the price](./element.png)",
			Images: []mcp.Image{{Base64: base64.StdEncoding.EncodeToString(asked),
				MIME: "image/png"}}}, nil
	}

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	if target != "e4" {
		t.Errorf("the driver was handed target %v, want e4", target)
	}
	evidence, err := s.store.ListArtifacts(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	kept := ""
	for _, artifact := range evidence {
		if path, _ := artifact.Meta["path"].(string); path != "" {
			raw, err := os.ReadFile(filepath.Join(s.store.DataDir(), path))
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) == string(asked) {
				kept = artifact.ID
			}
		}
	}
	if kept == "" {
		t.Fatal("the screenshot the call took was not kept as evidence")
	}
	prompts := s.promptsAfter(t, 0)
	last := prompts[len(prompts)-1]
	if !strings.Contains(last, "[screenshot "+kept+"] — one part of the page, the screenshot this call took") ||
		!strings.Contains(last, "The image attached to this message is the screenshot you took") {
		t.Errorf("the model was not shown the screenshot it took:\n%s", last)
	}
}

func TestAnActionFilesTheWholePageAndShowsTheScreen(t *testing.T) {
	const brief = "read the checkout to its foot"
	s := scriptedStep(t, brief,
		model.MockRule{
			When: brief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://shop.example/checkout"}`),
		},
		model.MockRule{When: `name="browser_navigate"`, Reply: "Read it."},
	)
	screen := append(append([]byte(nil), browser.OnePixelPNG...), "the screen"...)
	page := append(append([]byte(nil), browser.OnePixelPNG...), "the whole page"...)
	s.fake.Screens, s.fake.PageScreens = [][]byte{screen}, [][]byte{page}

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	evidence, err := s.store.ListArtifacts(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	read := func(rel string) string {
		raw, err := os.ReadFile(filepath.Join(s.store.DataDir(), rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	filed := 0
	for _, artifact := range evidence {
		path, _ := artifact.Meta["path"].(string)
		if !strings.HasSuffix(path, "page-1.png") {
			continue
		}
		filed++
		if read(path) != string(page) {
			t.Errorf("the evidence is not the whole page")
		}
		if on, _ := artifact.Meta["screen"].(string); read(on) != string(screen) {
			t.Errorf("the screen beside it is not the screen")
		}
	}
	if filed != 1 {
		t.Errorf("whole pages filed = %d, want 1", filed)
	}
	windows := 0
	for _, artifact := range evidence {
		if view, _ := artifact.Meta["view"].(string); view == "window" {
			windows++
			path, _ := artifact.Meta["path"].(string)
			if read(path) != string(screen) {
				t.Errorf("the window artifact is not the screen")
			}
		}
	}
	if windows != 1 {
		t.Errorf("windows filed = %d, want 1 beside the whole page", windows)
	}
}

func TestAScreenshotACallAskedForIsLabelledByWhatItAskedFor(t *testing.T) {
	for args, want := range map[string]string{
		`{}`:                          ViewWindow,
		`{"fullPage":true}`:           ViewPage,
		`{"target":"e12"}`:            ViewElement,
		`{"element":"the total"}`:     ViewElement,
		`{"fullPage":false,"type":1}`: ViewWindow,
	} {
		parsed := map[string]any{}
		_ = json.Unmarshal([]byte(args), &parsed)
		if got := askedView(parsed); got != want {
			t.Errorf("askedView(%s) = %s, want %s", args, got, want)
		}
	}

	s := scriptedStep(t, "keep the receipt")
	for n, asked := range []string{"", ViewPage, ViewElement} {
		_, saved, err := s.runner.recordShot(s.task, s.step, n+1, browser.OnePixelPNG, nil,
			"", asked, &Trail{})
		if err != nil {
			t.Fatal(err)
		}
		view, _ := saved.Window.Meta["view"].(string)
		taken, _ := saved.Window.Meta[MetaTaken].(string)
		body := saved.Window.Body
		switch asked {
		case "":
			if view != ViewWindow || taken != prompts.TakenAfter ||
				!strings.HasPrefix(body, "The browser window, taken automatically") {
				t.Errorf("an automatic shot is %s, %s: %s", view, taken, body)
			}
		case ViewPage:
			if view != ViewPage || taken != prompts.TakenAsked ||
				!strings.HasPrefix(body, "The whole page, top to bottom, asked for by the worker") {
				t.Errorf("a whole page the call asked for is %s, %s: %s", view, taken, body)
			}
		case ViewElement:
			if view != ViewElement || taken != prompts.TakenAsked ||
				!strings.HasPrefix(body, "One part of the page, asked for by the worker") {
				t.Errorf("an element the call asked for is %s, %s: %s", view, taken, body)
			}
		}
	}
}
