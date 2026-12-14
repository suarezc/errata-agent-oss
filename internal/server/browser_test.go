package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const browserBrief = "open the supplier's order page and get the order ready"

func browserScript() []model.MockRule {
	return append(spawns("The order page", browserBrief), []model.MockRule{

		{
			When: browserBrief, Unless: `name="browser_open"`,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/order", "why": "the order form"}`),
		},
		{
			When: `name="browser_open"`, Unless: `name="browser_click"`,
			Call: model.Calls("browser_click", `{"target": "e3", "element": "Quantity"}`),
		},
		{
			When: `name="browser_click"`, Unless: `name="browser_type"`,
			Call: model.Calls("browser_type",
				`{"target": "e3", "element": "Quantity", "text": "40"}`),
		},
		{

			When: `name="browser_type"`, Unless: `name="ask"`, Times: 1,
			Call: model.Calls(schema.WriteTool, `{
"path": "order.md",
"content": "40 units of part FW-220 at $12.48 each, $499.20 in total, delivering to the Portland warehouse."}`),
		},

		{
			When: `name="write"`, Unless: `name="ask"`,
			Call: model.Calls(schema.AskTool, `{"question":"Place the order for 40 units of part FW-220 with supplier.example, $499.20 on the company card on file, delivered to the Portland warehouse?"}`),
		},

		{
			When: "the owner said yes", Times: 1,
			Call: model.Calls(schema.LocatorClick, `{"role":"button","name":"Place order"}`),
		},
		{
			When:  "the owner said no",
			Reply: "You passed on it, so nothing was placed.",
		},
	}...)
}

func TestABrowserStepReadsThePageActsAndStopsShortOfTheSubmit(t *testing.T) {
	c := newClient(t, browserScript()...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the browser step to stand on its question",
		c.standing)

	step := hired(t, thread)
	if step.Kind != store.KindWorker {
		t.Fatalf("steps = %+v", thread.Steps)
	}

	sessions := fake.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("browser sessions = %d, want one", len(sessions))
	}
	session := sessions[0]
	if session.Profile() != browser.AgentProfile {
		t.Errorf("profile = %q — a browser step opens the agent's own identity",
			session.Profile())
	}

	if session.Closed() != 0 || session.ToolboxesClosed() != 0 {
		t.Errorf("the browser was closed %d times and its driver %d times — a run "+
			"waiting on the owner keeps both",
			session.Closed(), session.ToolboxesClosed())
	}

	if kept, _ := step.Meta["keptUntil"].(string); kept != "" {
		t.Errorf("the step parked its browser at %q — a waiting worker holds it", kept)
	}
	if step.Status != store.StepClaimed {
		t.Errorf("the worker is %s — a run holding its page has not landed", step.Status)
	}
	if !c.core.Runner.Relay.Waiting(step.ID) {
		t.Errorf("nothing is waiting on %s; the run let go of its page", step.ID)
	}
	for _, key := range []string{"kernelSession", "cdpUrl", "liveView"} {
		if value, _ := step.Meta[key].(string); value == "" {
			t.Errorf("the kept step records no %s: %v", key, step.Meta)
		}
	}
	if step.Meta["kernelSession"] != session.SessionID() {
		t.Errorf("the step names session %v, and the browser is %s",
			step.Meta["kernelSession"], session.SessionID())
	}
	want := []string{
		`browser_navigate {"url":"https://supplier.example/order"}`,
		`browser_click {"element":"Quantity","target":"e3"}`,
		`browser_type {"element":"Quantity","target":"e3","text":"40"}`,
	}
	if got := session.Actions(); !equalStrings(got, want) {
		t.Errorf("actions = %v, want %v", got, want)
	}

	snapshots := 0
	for _, call := range session.Calls() {
		if strings.HasPrefix(call, "browser_snapshot") {
			snapshots++
		}
	}
	if snapshots != 3 {
		t.Errorf("snapshots = %d, want one after each of the three actions", snapshots)
	}

	if session.Shots() != 3 {
		t.Errorf("screenshots = %d, want one after each of the three actions", session.Shots())
	}
	if step.Meta["browser"] != "fake" {
		t.Errorf("the step does not say which browser it ran on: %v", step.Meta)
	}
	if live, _ := step.Meta["liveView"].(string); !strings.Contains(live, "fake.invalid") {
		t.Errorf("the step did not record a live view: %v", step.Meta)
	}

	if last, _ := step.Meta["lastAction"].(string); !strings.HasPrefix(last, "browser_type") {
		t.Errorf("the step's last action = %q", last)
	}

	intents, results := 0, 0
	for _, e := range thread.Events {
		switch e.Type {
		case runner.EventBrowserIntent:
			intents++
		case runner.EventBrowserResult:
			results++
		}
	}
	if intents != 3 || results != 3 {
		t.Errorf("intents = %d, results = %d — want three of each", intents, results)
	}
	if !eventTypes(thread.Events)[runner.EventBrowserOpened] {
		t.Error("the browser's own events are not all on the record")
	}
	if eventTypes(thread.Events)[runner.EventBrowserClosed] {
		t.Error("the browser was closed on a step standing on its question")
	}

	shots := []string{}
	for n := 1; n <= 3; n++ {
		rel := turnlog.ShotPath(task.ID, step.ID, n)
		png, err := os.ReadFile(filepath.Join(c.dir, rel))
		if err != nil {
			t.Fatalf("screenshot %d: %v", n, err)
		}
		if !strings.HasPrefix(string(png), "\x89PNG") {
			t.Errorf("screenshot %d is not a PNG", n)
		}
		shots = append(shots, rel)
	}
	referenced := map[string]bool{}
	actions := 0
	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Screenshot != "" {
			referenced[turn.Screenshot] = true
		}
		if turn.Kind != turnlog.KindAction {
			continue
		}
		actions++

		if !strings.HasPrefix(turn.ToolInput, "{") || turn.ToolOutput == "" {
			t.Errorf("action turn = %+v", turn)
		}
	}
	if actions != 3 {
		t.Errorf("action turns = %d", actions)
	}
	for _, shot := range shots {
		if !referenced[shot] {
			t.Errorf("no turn line names %s", shot)
		}
	}

	screenshots := []store.Artifact{}
	for _, a := range thread.Artifacts {
		if _, ok := a.Meta["path"]; ok && a.Kind == store.KindEvidence {
			screenshots = append(screenshots, a)
		}
	}
	views := map[string]int{}
	for _, shot := range screenshots {
		view, _ := shot.Meta["view"].(string)
		views[view]++
	}
	if len(screenshots) != 6 || views["window"] != 3 || views["page"] != 3 {
		t.Fatalf("screenshot artifacts = %v, want 3 windows and 3 whole pages", views)
	}

	for _, shot := range screenshots {
		rec := record(c.server, newRequest(http.MethodGet, "/artifacts/"+shot.ID+"/file"))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the screenshot = %d: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Errorf("content type = %q", got)
		}
		if !strings.HasPrefix(rec.Body.String(), "\x89PNG") {
			t.Error("the file route did not answer with a PNG")
		}
	}

	rec := record(c.server, newRequest(http.MethodGet, "/steps/"+step.ID+"/latest-shot"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the latest shot = %d: %s", rec.Code, rec.Body.String())
	}
	newest, err := os.ReadFile(filepath.Join(c.dir, turnlog.ShotPath(task.ID, step.ID, 3)))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Body.String() != string(newest) {
		t.Error("the latest shot is not the newest one on disk")
	}

	if code := record(c.server, authless(http.MethodGet,
		"/steps/"+step.ID+"/latest-shot?token="+testToken)).Code; code != http.StatusOK {
		t.Errorf("the query token was not accepted on the image route: %d", code)
	}
	if code := record(c.server, authless(http.MethodGet,
		"/tasks/"+task.ID+"?token="+testToken)).Code; code != http.StatusUnauthorized {
		t.Errorf("the query token was accepted on a JSON route: %d", code)
	}

	turns := c.turns("/steps/" + step.ID + "/turns")
	var first turnlog.Turn
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			first = turn
			break
		}
	}
	if first.Params["tool_choice"] != "auto" {
		t.Errorf("params = %v — a turn of the loop may end in text instead of a call",
			first.Params)
	}

	if parallel, ok := first.Params["parallel_tool_calls"].(bool); !ok || !parallel {
		t.Errorf("params = %v — a turn's looks are asked for together", first.Params)
	}
	offered, _ := first.Params["tools"].(float64)

	if int(offered) != len(schema.Offered(schema.Worker, schema.Offer{})) || int(offered) != 32 {
		t.Errorf("tools offered = %v", first.Params["tools"])
	}

	if first.Commit == "" || first.PromptHash == "" {
		t.Errorf("turn = %+v — a line with no provenance cannot be compared with another",
			first)
	}

	action := turnlog.Turn{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindAction && turn.ToolName == "browser_navigate" {
			action = turn
		}
	}
	for _, want := range []string{"<snapshot cut=\"no\" compact=", "Place order", "[screenshot "} {
		if !strings.Contains(action.ToolOutput, want) {
			t.Errorf("the navigate's output does not carry %q:\n%s", want, action.ToolOutput)
		}
	}
	if strings.Contains(action.ToolOutput, "[actions left") {
		t.Errorf("the action budget is the runner's business and must not be shown to the model:\n%s", action.ToolOutput)
	}

	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel && strings.Contains(turn.Prompt, "<budget>") {
			t.Errorf("the browser opening still carries a budget:\n%s", turn.Prompt)
			break
		}
	}

	second := turnlog.Turn{}
	models := 0
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			models++
			if models == 2 {
				second = turn
			}
		}
	}
	for _, want := range []string{
		`<call id=`, `name="browser_open"`, "<call_output", "Place order",
	} {
		if !strings.Contains(second.Prompt, want) {
			t.Errorf("the second turn's conversation does not carry %q:\n%s", want, second.Prompt)
		}
	}

	if !strings.Contains(first.RawReply, `name="browser_open"`) {
		t.Errorf("the first reply on the record = %q", first.RawReply)
	}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel && turn.Screenshot != "" {
			t.Errorf("turn %d sent a screenshot to the model, and the page had a snapshot", turn.N)
		}
	}
}

func TestAPageWithNothingToReadFallsBackToTheScreenshot(t *testing.T) {
	c := newClient(t, append(append(spawns("The chart page", browserBrief),
		model.MockRule{When: browserBrief, Unless: "<image/>", Times: 1,
			Call: model.Calls("browser_open", `{"url": "https://supplier.example/chart", "why": "the page"}`)},
		model.MockRule{When: "<image/>", Reply: "The page is a canvas with nothing readable on it; the screenshot is what there is."},
	), dismisses("parked acts=")...)...)
	fake := browser.NewFake()
	fake.Snapshots = []string{"- canvas"}
	c.core.Runner.Browser = fake

	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the step to land", func(th core.Thread) bool {
		return hiredOne(th, store.StepDone)
	})
	turns := c.turns("/steps/" + hired(t, thread).ID + "/turns")

	if turns[0].Screenshot != "" {
		t.Errorf("the opening turn carried a picture: %+v", turns[0])
	}
	last := turns[len(turns)-1]
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel && turn.Seat == turnlog.SeatWorker {
			last = turn
		}
	}
	if last.Screenshot == "" {
		t.Fatalf("the model was never shown the screen: %+v", last)
	}
	if !strings.Contains(last.Prompt, "no snapshot worth reading") ||
		!strings.Contains(last.Prompt, "<user image=") {
		t.Errorf("the conversation does not carry the picture:\n%s", last.Prompt)
	}
	if last.Params["image"] != true {
		t.Errorf("params = %v", last.Params)
	}
}

func TestAStepWithNoDriverFailsSayingSo(t *testing.T) {
	c := newClient(t, append(spawns("The price list", browserBrief),
		model.MockRule{When: browserBrief, Times: 1, Call: model.Calls("browser_open",
			`{"url": "https://supplier.example/prices", "why": "the price list"}`)},
	)...)
	fake := browser.NewFake()
	fake.ToolsErr = errNoDriver
	c.core.Runner.Browser = fake

	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the step to fail", func(th core.Thread) bool {
		return hiredOne(th, store.StepFailed)
	})
	step := hired(t, thread)
	if !strings.Contains(step.Summary, "driver would not start") ||
		!strings.Contains(step.Summary, "npx") {
		t.Errorf("summary = %q", step.Summary)
	}

	if step.ResultDetail != runner.Detail(runner.ClassTool, "driver_unavailable") {
		t.Errorf("detail = %q", step.ResultDetail)
	}

	if fake.Sessions()[0].Closed() != 1 {
		t.Error("the browser was left running when the driver failed")
	}
}

var errNoDriver = errNoDriverText("the browser driver needs `npx` on PATH")

type errNoDriverText string

func (e errNoDriverText) Error() string { return string(e) }

func TestACaptchaEndsTheRunAndTheOwnersReplyPicksTheBrowserUp(t *testing.T) {
	const cleared = "Cleared it for you, carry on."
	const backAgain = "Back to the page"
	const wall = "supplier.example has put a CAPTCHA in front of the price list and " +
		"I will not try to defeat it. Can you clear it?"
	const past = "Past the wall now. The price list shows FW-220 at $12.48."
	c := newClient(t, append(spawns("The price list", browserBrief),

		model.MockRule{
			When: "<brief>\nThe price list", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/prices", "why": "the page"}`),
		},
		model.MockRule{When: "<brief>\nThe price list", Times: 1, Reply: wall},
		model.MockRule{When: wall, Times: 1, Call: tellCall(wall)},
		model.MockRule{When: wall, Times: 1, Reply: ""},

		model.MockRule{

			When: cleared, Unless: backAgain, Times: 1,
			Call: model.Calls(schema.SpawnTool, `{"title":"`+backAgain+`",`+
				`"brief":"the wall is cleared; go back to supplier.example/prices"}`),
		},
		workerGoing(),
		model.MockRule{
			When: "<brief>\n" + backAgain, Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/prices", "why": "back to the page"}`),
		},
		model.MockRule{When: "<brief>\n" + backAgain, Times: 1, Reply: past},
		model.MockRule{When: past, Times: 1, Call: tellCall(past)},
		model.MockRule{When: past, Times: 1, Reply: ""},
	)...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the owner to be told about the wall", func(th core.Thread) bool {
		// The run that told the owner must have ended. A reply read in the
		// middle of it is answered by that run's own scripted last turn.
		return hiredOne(th, store.StepParked) && eventTypes(th.Events)[runner.EventStepTold] &&
			eventTypes(th.Events)[runner.EventBrowserKept] &&
			eventTypes(th.Events)[core.EventRunEndedSilent]
	})
	if thread.Task.Status != store.TaskOpen {
		t.Fatalf("span = %s — the worker the owner was asked to unblock was let go",
			thread.Task.Status)
	}
	answer, err := core.Answer(c.store, task.ID)
	if err != nil || !strings.Contains(answer, "CAPTCHA") {
		t.Fatalf("the answer = %q (%v)", answer, err)
	}

	if !eventTypes(thread.Events)[runner.EventStepTold] {
		t.Error("the owner was never told about the wall")
	}
	for _, stamped := range []string{"question.asked", "question.answered"} {
		if eventTypes(thread.Events)[stamped] {
			t.Errorf("%s was written — the harness ruled on an ask", stamped)
		}
	}

	session := fake.Sessions()[0]
	if session.Closed() != 0 {
		t.Error("the browser was closed under the wall the owner was just asked to clear")
	}
	if session.ToolboxesClosed() != 1 {
		t.Error("the sidecar was left running; only the browser is worth keeping")
	}
	if !eventTypes(thread.Events)[runner.EventBrowserKept] {
		t.Error("the page the standing worker holds is not on the record as kept")
	}

	c.do(http.MethodPost, "/messages", map[string]any{"text": cleared}, http.StatusOK, nil)
	// Wait cancels work that is still running, so the worker the reply
	// started must finish first.
	c.waitFor(newest(t, c).Task.ID, "the reply's worker to finish", func(core.Thread) bool {
		th := newest(t, c)
		return eventTypes(th.Events)[runner.EventBrowserReattached] && session.Drivers() == 2
	})
	c.core.Wait()

	if len(fake.Sessions()) != 1 {
		t.Fatalf("sessions = %d — the reply opened a browser instead of taking the "+
			"one left standing", len(fake.Sessions()))
	}
	if session.Reattachments() != 1 {
		t.Errorf("reattachments = %d, want the one the reply made", session.Reattachments())
	}
	if session.Drivers() != 2 {
		t.Errorf("sidecars = %d, want one per run", session.Drivers())
	}
	if !eventTypes(newest(t, c).Events)[runner.EventBrowserReattached] {
		t.Error("the reattachment is not on the record")
	}
}

func newest(t *testing.T, c *client) core.Thread {
	t.Helper()
	tasks, err := c.store.ListTasks()
	if err != nil || len(tasks) == 0 {
		t.Fatalf("tasks = %v (%v)", tasks, err)
	}
	return c.thread(tasks[0].ID)
}

func TestAReplyWhoseBrowserIsGoneOpensAFreshOne(t *testing.T) {
	const cleared = "carry on"
	const backAgain = "Back to the page"
	const wall = "There is a CAPTCHA in the way. Can you clear it?"
	const read = "Started again in a new browser and read the price list: FW-220 is $12.48."
	c := newClient(t, append(spawns("The price list", browserBrief),

		model.MockRule{
			When: "<brief>\nThe price list", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/prices", "why": "the page"}`),
		},
		model.MockRule{When: "<brief>\nThe price list", Times: 1, Reply: wall},
		model.MockRule{When: wall, Times: 1, Reply: wall},

		model.MockRule{
			When: cleared, Unless: backAgain, Times: 1,
			Call: model.Calls(schema.SpawnTool, `{"title":"`+backAgain+`",`+
				`"brief":"the wall is cleared; go back to supplier.example/prices"}`),
		},
		workerGoing(),
		model.MockRule{
			When: "<brief>\n" + backAgain, Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://supplier.example/prices", "why": "back to the page"}`),
		},
		model.MockRule{When: "<brief>\n" + backAgain, Times: 1, Reply: read},
		model.MockRule{When: read, Times: 1, Call: tellCall(read)},
		model.MockRule{When: read, Times: 1, Reply: ""},
	)...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	task := c.ingest(browserBrief)
	c.waitFor(task.ID, "the worker to stand on the wall", func(th core.Thread) bool {
		return hiredOne(th, store.StepParked)
	})
	// The reply goes in a turn of its own, after the turn that relays the wall.
	waitUntilTrue(t, "the agent to relay the wall", func() bool {
		events, err := c.store.EventsOfType(core.EventLoopSaid, 20)
		if err != nil {
			return false
		}
		for _, event := range events {
			if event.ArtifactID == nil {
				continue
			}
			if said, err := c.store.GetArtifact(*event.ArtifactID); err == nil && said.Body == wall {
				return true
			}
		}
		return false
	})

	fake.ReattachErr = errGoneBrowser

	c.do(http.MethodPost, "/messages", map[string]any{"text": cleared}, http.StatusOK, nil)
	// Core.Wait cancels the workers still running, so the second worker reports first.
	waitUntilTrue(t, "the second worker to report", func() bool {
		tasks, err := c.store.ListTasks()
		if err != nil {
			return false
		}
		for _, one := range tasks {
			for _, step := range c.thread(one.ID).Steps {
				if step.Title == backAgain && step.Status == store.StepParked {
					return true
				}
			}
		}
		return false
	})
	c.core.Wait()

	if len(fake.Sessions()) != 2 {
		t.Fatalf("sessions = %d, want a fresh one for the second run", len(fake.Sessions()))
	}

	first := c.thread(task.ID)
	if kept, _ := hired(t, first).Meta["keptUntil"].(string); kept != "" {
		t.Errorf("the step claims to hold a browser: %v", hired(t, first).Meta)
	}
	closed := payloadOf(first.Events, runner.EventBrowserClosed)
	if !strings.Contains(string(closed), runner.ReasonGone) {
		t.Errorf("the record does not say the session had gone: %s", closed)
	}
}

var errGoneBrowser = errNoDriverText("this browser session no longer exists")

func TestAWriteTheLoopCannotStoreIsRefusedInItsOwnPlace(t *testing.T) {
	c := newClient(t,

		model.MockRule{When: theOrderPage, Unless: parse.RuleContentMissing, Times: 1,
			Call: model.Calls(schema.WriteTool, `{"path": "order.md", "content": ""}`)},

		model.MockRule{When: parse.RuleContentMissing,
			Reply: "The order could not be written up: what I wrote came back empty."},

		model.MockRule{When: "came back empty", Times: 1, Call: tellCall(
			"The order could not be written up: what it wrote came back empty.")},
		model.MockRule{When: "came back empty", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		model.MockRule{When: "came back empty", Times: 1, Reply: ""},
	)
	c.core.Runner.Browser = browser.NewFake()
	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the step to land and the loop to say so",
		func(th core.Thread) bool {
			if !hiredOne(th, store.StepDone) {
				return false
			}
			for _, a := range th.Artifacts {
				if a.Kind == store.KindAnswer && strings.Contains(a.Body, "came back empty") {
					return true
				}
			}
			return false
		})
	step := hired(t, thread)

	turns := c.turns("/steps/" + step.ID + "/turns")
	writes := 0
	for _, turn := range turns {
		if turn.ToolName == schema.WriteTool {
			writes++
			if !strings.Contains(turn.ToolOutput, schema.ReasonBadArguments) ||
				!strings.Contains(turn.ToolOutput, parse.RuleContentMissing) {
				t.Errorf("the refused write's output = %q", turn.ToolOutput)
			}
		}
	}
	if writes != 1 {
		t.Errorf("write calls = %d, want the one the script made", writes)
	}

	told, models := "", 0
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			models++
			if models == 2 {
				told = turn.Prompt
			}
		}
	}
	if !strings.Contains(told, parse.RuleContentMissing) {
		t.Errorf("the next turn was not told what was wrong:\n%s", told)
	}

	answer, err := core.Answer(c.store, task.ID)
	if err != nil || !strings.Contains(answer, "came back empty") {
		t.Errorf("the owner was not told what stopped it: %q (%v)", answer, err)
	}
	if !strings.Contains(string(payloadOf(thread.Events, runner.EventRequestFailed)),
		parse.RuleContentMissing) {
		t.Error("the failure did not keep the arguments it refused")
	}
}

const wildfireAsk = "name three organisations that would buy wildfire data"

func TestTheWebToolIsLoggedAsAToolTurn(t *testing.T) {
	c := newClient(t,
		model.MockRule{
			When: wildfireAsk, Unless: "<call_output",
			Call: model.Calls("web",
				`{"query":"organizations that buy wildfire measurement satellite data"}`),
		},
		model.MockRule{When: wildfireAsk, Reply: "Northlight Labs, Photon Space and Iberlux all buy or resell data of this kind."},
	)
	c.core.Runner.Web = fixedIndex(wildfireResults)
	task := c.ingest(wildfireAsk)

	thread := c.waitFor(task.ID, "the reader to answer", func(th core.Thread) bool {
		return len(th.Steps) == 1 && th.Steps[0].Status == store.StepDone
	})

	var tool *turnlog.Turn
	turns := c.turns("/steps/" + thread.Steps[0].ID + "/turns")
	for i, turn := range turns {
		if turn.Kind == turnlog.KindTool && turn.ToolName == "web" {
			tool = &turns[i]
		}
	}
	if tool == nil {
		t.Fatal("the web search is not on the step's record")
	}
	if !strings.Contains(tool.ToolInput, "wildfire measurement satellite data") {
		t.Errorf("input = %q", tool.ToolInput)
	}
	if !strings.Contains(tool.ToolOutput, "https://www.northlight.example") {
		t.Errorf("output = %q", tool.ToolOutput)
	}

	found := ""
	for _, event := range thread.Events {
		if event.Type != runner.EventToolCalled {
			continue
		}
		var payload struct {
			Tool  string `json:"tool"`
			Input string `json:"input"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Tool == "web" && strings.Contains(payload.Input, "wildfire") {
			found = payload.Input
		}
	}
	if found == "" {
		t.Error("no tool.called names the web search")
	}
}

func equalStrings(got, want []string) bool {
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

func TestARunRecordsTheToolsItWasActuallyGiven(t *testing.T) {
	c := newClient(t, browserScript()...)
	c.core.Runner.Browser = browser.NewFake()
	task := c.ingest(browserBrief)
	thread := c.waitFor(task.ID, "the run to stand on its question", c.standing)
	step := hired(t, thread)

	sets := turnlog.ToolSets(c.dir, task.ID, step.ID)
	if len(sets) != 1 {
		t.Fatalf("tool sets = %d — the list moved under a run that was handed one",
			len(sets))
	}
	hashes, listed := map[string]bool{}, [][]string{}
	for _, set := range sets {
		var written []model.ToolDef
		if err := json.Unmarshal(set.Raw, &written); err != nil {
			t.Fatalf("%s does not round-trip to definitions: %v", set.Path, err)
		}
		names := []string{}
		for _, def := range written {
			names = append(names, def.Name)
			if def.Description == "" || len(def.Parameters) == 0 {
				t.Errorf("%s was written without what it was described as: %+v",
					def.Name, def)
			}
			if def.Name == "browser_tabs" &&
				!strings.Contains(string(def.Parameters), "additionalProperties") {
				t.Errorf("the parameters were not written as they went on the wire: %s",
					def.Parameters)
			}
		}
		hashes[set.Hash] = true
		listed = append(listed, names)
	}

	if !equalStrings(listed[0], schema.Names(schema.Offered(schema.Worker, schema.Offer{}))) {
		t.Errorf("the list = %v", listed[0])
	}
	on := strings.Join(listed[0], " ")
	for _, name := range []string{"click", "look", "vault_fill", "vault_list",
		"revoke_session"} {
		if !strings.Contains(on, name) {
			t.Errorf("the worker's first list has no %s on it: %v", name, listed[0])
		}
	}
	if len(hashes) != 1 {
		t.Errorf("the list was written under %d fingerprints, want one", len(hashes))
	}

	lines := 0
	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		lines++
		if !hashes[turn.ToolsHash] {
			t.Errorf("turn %d says tools_hash %q, which no written list hashes to",
				turn.N, turn.ToolsHash)
		}
		if turn.PromptHash == "" {
			t.Errorf("turn %d lost its prompt hash", turn.N)
		}
	}
	if lines == 0 {
		t.Fatal("no model turns to check")
	}

	var served struct {
		StepID string          `json:"stepId"`
		Hash   string          `json:"hash"`
		Path   string          `json:"path"`
		Sets   int             `json:"sets"`
		Tools  []model.ToolDef `json:"tools"`
	}
	c.do(http.MethodGet, "/steps/"+step.ID+"/tools", nil, http.StatusOK, &served)
	newest := sets[len(sets)-1]
	if served.Hash != newest.Hash || served.Sets != len(sets) {
		t.Fatalf("GET /steps/%s/tools = %+v", step.ID, served)
	}
	for i, def := range served.Tools {
		if def.Name != listed[len(listed)-1][i] {
			t.Errorf("tool %d came back as %s, and was written as %s",
				i, def.Name, listed[len(listed)-1][i])
		}
	}
}

func TestAMissingProfileFieldIsAskedForAndThenTypedIn(t *testing.T) {
	const checkoutBrief = "book two seats for the Thursday showing and stop at the button"
	const question = "The checkout needs a phone number for the order confirmation. " +
		"What number should I use?"
	const phone = "+1 561 555 0134"
	const worker = "<brief>\nThe checkout"

	c := newClient(t, append(spawns("The checkout", checkoutBrief),

		model.MockRule{
			When: worker, Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://cinema.example/checkout", "why": "the page"}`),
		},
		model.MockRule{
			When: worker, Unless: `name="ask"`, Times: 1,
			Call: model.Calls(schema.AskTool, `{"question":"`+question+`"}`),
		},

		model.MockRule{
			When: `waiting="yes"`, Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+question+
				`","attach":null}]}`),
		},
		model.MockRule{When: schema.TellTool, Unless: phone, Times: 1,
			Reply: "Waiting on the number."},

		model.MockRule{
			When: "Use " + phone, Times: 1,
			Call: model.Calls(schema.SteerTool,
				`{"worker":"{{worker}}","text":"use `+phone+`"}`),
		},
		model.MockRule{When: `"carried_on"`, Times: 1, Reply: "Passed it on."},

		model.MockRule{
			When: `"words":"use ` + phone, Times: 1,
			Call: model.Calls("browser_type",
				`{"target": "e3", "element": "Phone number", "text": "`+phone+`"}`),
		},
		model.MockRule{When: `name="browser_type"`,
			Reply: "Typed the phone number you sent into the checkout and the form is complete."},
	)...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	c.do(http.MethodPut, "/owner", map[string]any{
		"name": "Alex Rivera", "email": "alex@errata.example",
	}, http.StatusOK, nil)

	task := c.ingest(checkoutBrief)
	c.waitFor(task.ID, "the loop to ask for the phone number", func(th core.Thread) bool {
		return countEvents(th.Events, runner.EventStepTold) > 0
	})

	if fake.Sessions()[0].Closed() != 0 {
		t.Error("the browser was closed under a worker that is waiting on an answer")
	}

	c.do(http.MethodPost, "/messages", map[string]any{"text": "Use " + phone},
		http.StatusOK, nil)
	waitUntilTrue(t, "the answer to be typed into the page", func() bool {
		for _, call := range fake.Sessions()[0].Actions() {
			if strings.HasPrefix(call, "browser_type") && strings.Contains(call, phone) {
				return true
			}
		}
		return false
	})

	if opened := len(fake.Sessions()); opened != 1 {
		t.Errorf("the page was opened %d times — the worker let go of it to ask", opened)
	}

	total := 0
	for _, span := range allThreads(t, c) {
		total += countEvents(span.Events, runner.EventStepTold)
	}
	if total != 1 {
		t.Errorf("the owner was written to %d times, want once", total)
	}
}
