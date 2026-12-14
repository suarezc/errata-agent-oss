package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func mapping(t *testing.T, c *Core) (store.Task, store.Step) {
	t.Helper()
	task, err := c.Store.CreateTask("map the housing options", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.StepKind("browser"), Title: "Plot the listings on a map",
		Brief: "plot them",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Store.ClaimStep(step.ID); err != nil || !got {
		t.Fatalf("claim = %v, %v", got, err)
	}
	ids := store.EventIDs{TaskID: task.ID, StepID: step.ID}
	say := func(kind string, payload map[string]any) {
		t.Helper()
		if err := c.Store.Append(kind, ids, payload); err != nil {
			t.Fatal(err)
		}
	}
	say(runner.EventBrowserOpened, map[string]any{
		"browser": "kernel", "profile": "agent", "session": "s-1",
	})

	say(runner.EventBrowserResult, map[string]any{
		"tool":   "navigate",
		"detail": `navigate {"url":"https://www.google.com/maps/d/edit?mid=1AbC"}`,
		"outcome": "- Page URL: https://www.google.com/maps/d/edit?mid=1AbC&hl=en\n" +
			"- Page Title: Untitled map — Google My Maps",
		"durationMs": 1200,
	})

	for i := 0; i < 8; i++ {
		say(runner.EventBrowserResult, map[string]any{
			"tool":       "click",
			"detail":     `click {"name":"Add marker","role":"button"}`,
			"outcome":    "ok",
			"durationMs": 900,
		})
	}

	for i := 0; i < 3; i++ {
		say(runner.EventBrowserResult, map[string]any{
			"tool":       "click",
			"detail":     `click {"name":"Untitled layer","role":"button"}`,
			"outcome":    `the "Untitled layer" button ` + runner.RefusalMarks[1],
			"durationMs": 30000,
		})
	}
	say(runner.EventArtifactCreated, map[string]any{
		"kind": "note", "title": "Compiled housing list", "chars": 812,
	})
	return task, step
}

func held(t *testing.T, c *Core, stepID string, after time.Duration) {
	t.Helper()
	events, err := c.Store.EventsForStep(stepID)
	if err != nil || len(events) == 0 {
		t.Fatalf("events = %d, %v", len(events), err)
	}
	last, err := time.Parse(time.RFC3339, events[len(events)-1].At)
	if err != nil {
		t.Fatal(err)
	}
	prompts.Now = func() time.Time { return last.Add(after) }
	t.Cleanup(func() { prompts.Now = time.Now })
}

func TestARunningBrowserStepSaysWhereItIsAndWhatItIsDoing(t *testing.T) {
	c := loop(t)
	_, step := mapping(t, c)
	held(t, c, step.ID, 34*time.Second)

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	progress := state.Tasks[0].Steps[0].Progress
	if progress == nil {
		t.Fatal("a running step says nothing about where it is")
	}
	const want = `browser kernel · on google.com/maps/d · 12 hands, ` +
		`last: click "Untitled layer" 34 s ago (30 s), 3 refused in a row · ` +
		`artifacts: "Compiled housing list"`
	if got := progress.Line("browser"); got != want {
		t.Errorf("the step's progress is\n  %s\nand should be\n  %s", got, want)
	}

	rendered := wholeOf(t, tools.ReadRecord(c.Store, state.Tasks[0].ID, c.stepProgress))
	if !strings.Contains(rendered, "<progress>"+want+"</progress>") {
		t.Errorf("the state does not carry the progress line:\n%s", rendered)
	}
	title := strings.Index(rendered, "<title>Plot the listings on a map</title>")
	if at := strings.Index(rendered, "<progress>"); at < title {
		t.Errorf("the progress is not written after the title:\n%s", rendered)
	}
}

func TestARunningReaderSaysHowManyToolsItHasCalled(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("what do the listings say", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the listings", Brief: "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Store.ClaimStep(step.ID); err != nil || !got {
		t.Fatalf("claim = %v, %v", got, err)
	}
	ids := store.EventIDs{TaskID: task.ID, StepID: step.ID}
	if err := c.Store.Append(runner.EventArtifactCreated, ids, map[string]any{
		"kind": "note", "title": "What the listings say",
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := c.Store.Append(runner.EventToolCalled, ids, map[string]any{
			"tool": "search_record", "outputChars": 400,
		}); err != nil {
			t.Fatal(err)
		}
	}
	held(t, c, step.ID, 40*time.Second)

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	const want = `worker · 6 tool calls, last: search_record 40 s ago · ` +
		`artifacts: "What the listings say"`
	if got := state.Tasks[0].Steps[0].Progress.Line("worker"); got != want {
		t.Errorf("the step's progress is\n  %s\nand should be\n  %s", got, want)
	}
}

func TestAStepThatIsNotRunningHasNoProgress(t *testing.T) {
	c := loop(t)
	task, step := mapping(t, c)
	if err := c.Store.FinishStep(step.ID, store.StepDone, "Plotted six of them.", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Write it up", Brief: "write",
	}); err != nil {
		t.Fatal(err)
	}
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	for _, live := range state.Tasks[0].Steps {
		if live.Progress != nil {
			t.Errorf("a %s step says where it is: %+v", live.Status, live.Progress)
		}
	}
	if rendered := wholeOf(t, tools.ReadRecord(c.Store, state.Tasks[0].ID,
		c.stepProgress)); strings.Contains(rendered, "<progress>") {
		t.Errorf("nothing is running and the task still reads back with "+
			"progress:\n%s", rendered)
	}
}

func TestAStepThatHasMadeNoHandsNamesNoPageAndNoHand(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("map the housing options", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.StepKind("browser"), Title: "Plot them", Brief: "plot",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Store.ClaimStep(step.ID); err != nil || !got {
		t.Fatalf("claim = %v, %v", got, err)
	}
	if err := c.Store.Append(runner.EventBrowserOpened,
		store.EventIDs{TaskID: task.ID, StepID: step.ID},
		map[string]any{"browser": "local"}); err != nil {
		t.Fatal(err)
	}
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	progress := state.Tasks[0].Steps[0].Progress
	if progress == nil || progress.Host != "" || progress.Hands != 0 || progress.LastHand != "" {
		t.Fatalf("a step that has made no hands = %+v", progress)
	}
	if got := progress.Line("browser"); got != "browser local" {
		t.Errorf("progress = %q", got)
	}
}

func TestNothingAPageSaidReachesTheState(t *testing.T) {
	c := loop(t)
	_, step := mapping(t, c)
	const sentinel = "PRIVATE-LANDLORD-PHONE-5551234"
	if err := c.Store.Append(runner.EventBrowserResult,
		store.EventIDs{StepID: step.ID},
		map[string]any{
			"tool":   "look",
			"detail": `look {"name":"Contact","role":"link"}`,
			"outcome": "- Page URL: https://google.com/maps/d/edit\nread Contact: " +
				sentinel,
			"durationMs": 400,
		}); err != nil {
		t.Fatal(err)
	}
	held(t, c, step.ID, time.Second)

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	rendered := wholeOf(t, tools.ReadRecord(c.Store, state.Tasks[0].ID, c.stepProgress))
	if strings.Contains(rendered, sentinel) {
		t.Errorf("what the page said is in what the turn reads:\n%s", rendered)
	}

	if strings.Contains(rendered, "Untitled map") {
		t.Errorf("the page's title is in what the turn reads:\n%s", rendered)
	}

	line := state.Tasks[0].Steps[0].Progress.Line("browser")
	if !strings.Contains(line, `look "Contact"`) || !strings.Contains(line, "13 hands") {
		t.Errorf("progress = %q", line)
	}
}

func TestAnAddressIsAHostAndTwoSegments(t *testing.T) {
	for _, c := range []struct{ address, host, page string }{
		{"https://www.google.com/maps/d/edit?mid=1AbC&hl=en", "google.com", "maps/d"},
		{"https://google.com/maps/d/viewer/deep/deeper", "google.com", "maps/d"},
		{"https://WWW.Example.com/", "example.com", ""},
		{"https://example.com/one?q=two", "example.com", "one"},
		{"about:blank", "", ""},
		{"", "", ""},
	} {
		host, page := pageOf(c.address)
		if host != c.host || page != c.page {
			t.Errorf("pageOf(%q) = %q, %q; want %q, %q",
				c.address, host, page, c.host, c.page)
		}
	}
}

func TestRefusedInARowIsTheRunOnTheEnd(t *testing.T) {
	c := loop(t)
	_, step := mapping(t, c)
	ids := store.EventIDs{StepID: step.ID}
	if err := c.Store.Append(runner.EventBrowserResult, ids, map[string]any{
		"tool": "click", "detail": `click {"name":"Save","role":"button"}`, "outcome": "ok",
	}); err != nil {
		t.Fatal(err)
	}
	events, err := c.Store.EventsForStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := progressOf(events); got.Refused != 0 {
		t.Errorf("a hand that acted did not end the run: %d refused", got.Refused)
	}
}

func TestALongControlNameIsClipped(t *testing.T) {
	long := strings.Repeat("x", HandChars+20)
	got := handOf("click", fmt.Sprintf(`click {"name":%q}`, long))
	if want := `click "` + strings.Repeat("x", HandChars-1) + `…"`; got != want {
		t.Errorf("handOf = %q, want %q", got, want)
	}

	if got := handOf("look", "look {}"); got != "look" {
		t.Errorf("handOf = %q", got)
	}
	if got := handOf("click", `click {"role":"button"}`); got != "click button" {
		t.Errorf("handOf = %q", got)
	}
}
