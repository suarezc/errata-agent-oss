package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

// holdBrowser opens a browser for a worker of its own span, and returns what
// closes it.
func holdBrowser(t *testing.T, c *Core, title string) (store.Step, *runner.Hands) {
	t.Helper()
	span, err := c.Store.CreateTask("hold a page: "+title, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{TaskID: span.ID, Kind: store.KindWorker,
		Title: title, Brief: title})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.Store.ClaimStep(step.ID); err != nil || !ok {
		t.Fatalf("claim %s: %v", step.ID, err)
	}
	caller := &runner.Caller{Store: c.Store, Models: c.Models, StepID: step.ID,
		LogPath: turnlog.ChannelPath("hold-" + step.ID)}
	hands := c.Runner.OpenHands(span, step, caller, c.Runner.ToolSet(span.ID, step.ID),
		c.Runner.SecretsFor(step.ID), "", schema.Worker)
	if _, _, err := hands.Run(t.Context(), model.FunctionCall{ID: "hold-" + step.ID,
		Name: schema.BrowserOpenTool, Arguments: json.RawMessage(
			`{"url":"https://shop.example/checkout","why":"the checkout"}`)}); err != nil {
		t.Fatal(err)
	}
	return step, hands
}

func loopSaw(t *testing.T, c *Core) string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	whole := ""
	for _, turn := range turns {
		whole += turn.Prompt + "\n"
	}
	return whole
}

func TestAWorkerThatGetsNoBrowserParksWithABlockAndASteerTriesAgain(t *testing.T) {
	fake := browser.NewFake()
	fake.OneAtATime, fake.Copies = true, true
	c := loopWith(t, fake,
		model.MockRule{When: "price the fare", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Price the fare","brief":"read the fare page"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Unless: "parked acts=",
			Times: 1, Reply: "On it."},
		model.MockRule{When: "has failed 1 time for", Times: 1,
			Call: model.Calls(schema.SteerTool, `{"worker":"{{worker}}","text":"try again"}`)},
		model.MockRule{When: `"next_turn"`, Times: 1, Reply: "Passed it on."},
		model.MockRule{When: "has failed 2 times", Times: 1, Reply: "Still no browser."},

		model.MockRule{When: "<brief>\nPrice the fare", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url":"https://rail.example/fares","why":"the fare"}`)},
		model.MockRule{When: "go on now", Times: 1, Reply: "The fare is 40 euros."},
	)
	one := 1
	c.Runner.Copies = &one
	c.Runner.BrowserWait = 200 * time.Millisecond

	checkout, holding := holdBrowser(t, c, "Hold the checkout")
	reader, reading := holdBrowser(t, c, "Read the timetable")
	defer reading.Close(context.Background())
	if fake.OpenCopies() != 1 {
		t.Fatalf("copies open = %d, want the one the cap allows", fake.OpenCopies())
	}

	span, err := c.Store.CreateTask("price the fare to Lyon", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to park a second time without a browser", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepParked &&
			runner.BrowserMisses(step) == 2 && strings.Contains(loopSaw(t, c), "2 times")
	})

	saw := loopSaw(t, c)
	for _, want := range []string{
		`<worker id="` + worker.ID + `" parked`,
		"Worker " + worker.ID + " did not get a browser",
		"has failed 1 time for this worker",
		"has failed 2 times for this worker",
		checkout.ID + " (Hold the checkout): the writable browser",
		reader.ID + " (Read the timetable): a read copy",
	} {
		if !strings.Contains(saw, want) {
			t.Errorf("the agent's window lacks %q", want)
		}
	}
	events, err := c.Store.EventsForTask(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	none, waiting := 0, 0
	for _, event := range events {
		switch event.Type {
		case runner.EventBrowserNone:
			none++
		case runner.EventBrowserWaiting:
			waiting++
		}
	}
	if none != 2 || waiting != 2 {
		t.Errorf("browser.none = %d, browser.waiting = %d, want 2 of each", none, waiting)
	}

	holding.Close(context.Background())
	if !c.Steer(worker.ID, "go on now") {
		t.Fatal("the browserless park could not be steered")
	}
	waitUntil(t, "the steered worker to open a browser and report", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && strings.Contains(step.Summary, "40 euros")
	})
	c.Wait()
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if runner.BrowserMisses(step) != 2 {
		t.Errorf("misses = %d after the open went through", runner.BrowserMisses(step))
	}
	if _, parked := runner.Wanted(step); parked {
		t.Error("the worker is still listed as parked without a browser")
	}
}
