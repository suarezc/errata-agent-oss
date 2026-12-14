package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const theRoomPage = `- Page URL: https://rooms.example/garden-side
- Page Title: The garden-side room
- Page Snapshot:
- heading "The garden-side room" [ref=e1]
- button "More photos" [ref=e2]
- button "Book the garden-side room for $44.20" [ref=e3]`

var theRoomRefs = map[string]string{
	"e1": `heading "The garden-side room"`,
	"e2": `button "More photos"`,
	"e3": `button "Book the garden-side room for $44.20"`,
}

var theRoomForm = browser.FakeForm{Action: "/book", Method: "post"}

type sensed struct {
	store *store.Store
	fake  *browser.Fake
	tools *browserTools
	task  store.Task
	step  store.Step
}

func onARoomPage(t *testing.T, consequential bool) *sensed {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	task, err := db.CreateTask("Book the room for the two nights.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book the room",
		Brief: "book the garden-side room", Consequential: consequential,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := browser.NewFake()
	fake.Snapshots = []string{theRoomPage}
	fake.ToolList = runCodeTools()
	fake.Refs = theRoomRefs

	fake.Submitters = map[string]browser.FakeForm{
		"Book the garden-side room for $44.20": theRoomForm, "e3": theRoomForm,
	}
	session, err := fake.Open(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { toolbox.Close() })

	runner := &Runner{Store: db}
	secrets := runner.secretsFor(step.ID)
	return &sensed{
		store: db, fake: fake, task: task, step: step,
		tools: &browserTools{
			runner: runner, secrets: secrets, eventIDs: ids(task.ID, step.ID),
			task: task, step: step, session: session, toolbox: toolbox,
			caller: &Caller{Store: db, LogPath: turnlog.StepPath(task.ID, step.ID),
				Secrets: secrets},
		},
	}
}

func (w *sensed) hand(t *testing.T, name, arguments string) string {
	t.Helper()
	out, _, handled := w.tools.locator(t.Context(), model.FunctionCall{
		ID: "h1", Name: name, Arguments: json.RawMessage(arguments),
	})
	if !handled {
		t.Fatalf("%s was not one of the worker's own hands", name)
	}
	return out.Output
}

func (w *sensed) noticed(t *testing.T) []map[string]any {
	t.Helper()
	events, err := w.store.EventsForTask(w.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range events {
		if event.Type != EventPressNoticed {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func (w *sensed) pressed(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, call := range w.fake.Sessions()[0].Actions() {
		if strings.HasPrefix(call, RunCodeTool) {
			out = append(out, call)
		}
	}
	return out
}

func TestAConsequentialStepPressesTheSubmitAndNoticesIt(t *testing.T) {
	w := onARoomPage(t, true)
	said := w.hand(t, schema.LocatorClick,
		`{"role":"button","name":"Book the garden-side room for $44.20"}`)

	if !strings.Contains(said, `clicked "Book the garden-side room for $44.20" button`) {
		t.Fatalf("the control was not pressed:\n%s", said)
	}
	if containsAny(said, RefusalMarks) {
		t.Errorf("a press that was made reads as a refused hand:\n%s", said)
	}

	if strings.Contains(said, browser.SubmitsValue) {
		t.Errorf("the worker was shown the sensor's own value:\n%s", said)
	}

	calls := w.pressed(t)
	if len(calls) != 1 {
		t.Fatalf("hands = %v, want the one press", calls)
	}
	if !strings.Contains(calls[0], browser.SubmitsValue) ||
		!strings.Contains(calls[0], ".click(") {
		t.Errorf("the hand did not ask and press: %s", calls[0])
	}

	holds := w.noticed(t)
	if len(holds) != 1 {
		t.Fatalf("press.noticed = %v, want the one press", holds)
	}
	one := holds[0]
	if one["tool"] != schema.LocatorClick || one["role"] != "button" ||
		one["name"] != "Book the garden-side room for $44.20" {
		t.Errorf("press.noticed does not name the hand: %v", one)
	}
	if one["step"] != w.step.ID || one["host"] != "rooms.example" {
		t.Errorf("press.noticed does not say where it was: %v", one)
	}
	form, _ := one["form"].(map[string]any)
	if form["action"] != "/book" || form["method"] != "post" {
		t.Errorf("press.noticed does not carry the form: %v", one)
	}
}

func TestAStepThatIsNotMarkedNoticesNothing(t *testing.T) {
	w := onARoomPage(t, false)
	said := w.hand(t, schema.LocatorClick,
		`{"role":"button","name":"Book the garden-side room for $44.20"}`)

	if !strings.Contains(said, `clicked "Book the garden-side room for $44.20" button`) {
		t.Fatalf("the control was not pressed:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 0 {
		t.Errorf("press.noticed on an unmarked step: %v", holds)
	}

	if anyContains(w.pressed(t), browser.SubmitsValue) {
		t.Error("an unmarked step carried the sensor")
	}
}

func TestAConsequentialStepNoticesNothingAboutWhatSubmitsNothing(t *testing.T) {
	w := onARoomPage(t, true)
	said := w.hand(t, schema.LocatorClick, `{"role":"button","name":"More photos"}`)

	if !strings.Contains(said, `clicked "More photos" button`) {
		t.Errorf("the control was not pressed:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 0 {
		t.Errorf("press.noticed for a control that submits nothing: %v", holds)
	}
}

func TestAFillOnAConsequentialStepIsNotSensed(t *testing.T) {
	w := onARoomPage(t, true)
	said := w.hand(t, schema.LocatorFill, `{"label":"Name","text":"Alex Rivera"}`)

	if containsAny(said, RefusalMarks) {
		t.Fatalf("the fill was refused:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 0 {
		t.Errorf("press.noticed for a fill: %v", holds)
	}
	if anyContains(w.fake.Sessions()[0].Calls(), browser.SubmitsValue) {
		t.Error("a fill carried the sensor")
	}
}

func TestEnterIsNoticedInAFormAndOtherKeysAreNot(t *testing.T) {
	w := onARoomPage(t, true)
	w.fake.Cursor = &browser.FakeForm{Action: "/book", Method: "post"}

	said := w.hand(t, schema.LocatorPress, `{"key":"Enter"}`)
	if !strings.Contains(said, `pressed "Enter"`) {
		t.Fatalf("Enter was not pressed:\n%s", said)
	}
	if containsAny(said, RefusalMarks) {
		t.Errorf("the press reads as a refused hand:\n%s", said)
	}
	holds := w.noticed(t)
	if len(holds) != 1 || holds[0]["tool"] != schema.LocatorPress || holds[0]["key"] != "Enter" {
		t.Fatalf("press.noticed = %v", holds)
	}
	if form, _ := holds[0]["form"].(map[string]any); form["action"] != "/book" {
		t.Errorf("press.noticed does not carry the form the cursor was in: %v", holds[0])
	}

	if said := w.hand(t, schema.LocatorPress, `{"key":"Escape"}`); !strings.Contains(said, `pressed "Escape"`) {
		t.Errorf("Escape was not pressed:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 1 {
		t.Errorf("press.noticed = %v, want only the Enter", holds)
	}
}

func TestEnterOutsideAFormIsNoticedNowhere(t *testing.T) {
	w := onARoomPage(t, true)
	if said := w.hand(t, schema.LocatorPress, `{"key":"Enter"}`); !strings.Contains(said, `pressed "Enter"`) {
		t.Errorf("Enter was not pressed:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 0 {
		t.Errorf("press.noticed = %v", holds)
	}
}

func TestASensorThatCouldNotLookPressesAnyway(t *testing.T) {
	w := onARoomPage(t, true)
	w.fake.Answer = func(_ string, args map[string]any) (mcp.CallResult, error) {
		code, _ := args["code"].(string)
		if !strings.Contains(code, browser.SubmitsValue) {
			return mcp.CallResult{Text: "### Result\nran on the fake browser."}, nil
		}
		return mcp.CallResult{
			Text: `{"errata":true,"frame":"","value":"` + browser.UnseenValue + `"}`}, nil
	}
	said := w.hand(t, schema.LocatorClick,
		`{"role":"button","name":"Book the garden-side room for $44.20"}`)

	if !strings.Contains(said, `clicked "Book the garden-side room for $44.20" button`) {
		t.Errorf("the hand did not act:\n%s", said)
	}
	if strings.Contains(said, browser.UnseenValue) {
		t.Errorf("the worker was shown this system's own marker:\n%s", said)
	}
	if holds := w.noticed(t); len(holds) != 0 {
		t.Errorf("press.noticed for a press nothing looked at: %v", holds)
	}
	events, err := w.store.EventsForTask(w.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := ""
	for _, event := range events {
		if event.Type == EventBrowserResult {
			result = string(event.Payload)
		}
	}
	if !strings.Contains(result, SensorUnseen) {
		t.Errorf("the record does not say the sensor could not look: %s", result)
	}
}

func containsAny(text string, marks []string) bool {
	for _, mark := range marks {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}
