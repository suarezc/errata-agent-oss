package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func TestACallessWorkerParksAndTheParkStandsAfterTheLoopEnds(t *testing.T) {
	const searching = "Actively searching for well-reviewed hostels in Kyoto."
	const said = "Nothing has come back from that yet, so here is where it stands."

	gate := make(chan struct{})
	c := loop(t,

		model.MockRule{When: `parked acts="0"`, Times: 1, Hold: gate,
			Call: tellCall(said)},
		model.MockRule{When: `parked acts="0"`, Times: 1, Reply: ""},
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},

		model.MockRule{When: "<brief>\nFind a hostel", Times: 1, Reply: searching},
	)

	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	ran := make(chan error, 1)
	go func() { ran <- c.Run(context.Background(), span.ID) }()
	worker := waitForWorker(t, c, span.ID)

	waitUntil(t, "the worker to park", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepParked
	})
	parked, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(parked.Summary, "Actively searching") {
		t.Errorf("the parked step says %q for itself", parked.Summary)
	}
	if _, stamped := store.ParkedAt(parked); !stamped {
		t.Error("the park carries no moment, so nothing can ever expire it")
	}

	want := `<worker id="` + worker.ID + `" parked acts="0">`
	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, want) {
		t.Errorf("the block on the loop's window is %q, want it to carry %q", block, want)
	}

	release()
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
	c.Wait()

	after, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.StepParked {
		t.Fatalf("the park is %s — the loop's own end took a worker a steer could still reach",
			after.Status)
	}
	if !strings.Contains(after.Summary, "Actively searching") {
		t.Errorf("the parked step lost its last word: %q", after.Summary)
	}
	if status := spanStatus(t, c, span.ID); status != store.TaskOpen {
		t.Fatalf("span = %s with a park standing under it", status)
	}
	if recorded(t, c, EventStepRetired) {
		t.Error("the park was retired by something other than a steer or its expiry")
	}

	answer, err := Answer(c.Store, span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(answer, "Actively searching") {
		t.Errorf("the span's answer is the worker's own words:\n%s", answer)
	}
	if !strings.Contains(answer, said) {
		t.Errorf("the span's answer is not the loop's words:\n%s", answer)
	}
	artifacts, err := c.Store.ListArtifacts(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	report := false
	for _, a := range artifacts {
		if !strings.Contains(a.Body, "Actively searching") {
			continue
		}
		if a.Kind == store.KindAnswer {
			t.Errorf("the worker's report is filed as an answer of the span: %s", a.ID)
		}
		if a.Kind == store.KindDigest {
			report = true
		}
	}
	if !report {
		t.Error("the worker's report so far is not on the record at all")
	}
}

func TestAWorkerThatCalledAndThenStoppedParksTheSameWay(t *testing.T) {
	gate := make(chan struct{})
	c := loop(t,

		model.MockRule{When: `parked acts="1"`, Times: 1, Hold: gate, Reply: "Paper Hostel it is."},
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},
		model.MockRule{When: "<brief>\nFind a hostel", Unless: "Paper Hostel", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"Kyoto hostel"}`)},
		model.MockRule{When: "Paper Hostel Kyoto, from ¥4,200", Times: 1,
			Reply: "Paper Hostel Kyoto, a bed from ¥4,200."},
	)
	c.Runner.Web = fixedIndex("Paper Hostel Kyoto, from ¥4,200 a bed")
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	ran := make(chan error, 1)
	go func() { ran <- c.Run(context.Background(), span.ID) }()
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to park", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepParked
	})
	want := `<worker id="` + worker.ID + `" parked acts="1">`
	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, want) {
		t.Errorf("the block on the loop's window is %q, want it to carry %q", block, want)
	}
	release()
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
}

func TestASteerStartsTheParkedWorkerAgainOnItsOwnThread(t *testing.T) {
	const stopped = "The Kyoto listings all want a date before they will price."
	const went = "With the 14th: Paper Hostel, ¥4,200 a bed."
	c := loop(t,

		model.MockRule{When: "parked acts=", Times: 1,
			Call: model.Calls(schema.SteerTool,
				`{"worker":"{{worker}}","text":"the 14th of November"}`)},
		model.MockRule{When: `"next_turn"`, Times: 1, Reply: "Passed it on."},
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},
		model.MockRule{When: "<brief>\nFind a hostel", Unless: "14th of November",
			Times: 1, Reply: stopped},

		model.MockRule{When: "14th of November", Times: 1, Reply: went},
	)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the steered worker to stop again", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && strings.Contains(step.Summary, "¥4,200")
	})
	c.Wait()

	steps, err := c.Store.ListSteps(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	workers := 0
	for _, step := range steps {
		if spawned, _ := step.Meta[runner.MetaSpawned].(bool); spawned {
			workers++
		}
	}
	if workers != 1 {
		t.Fatalf("workers = %d — the steer built a second one instead of going on", workers)
	}
	if !recorded(t, c, EventWorkerResumed) {
		t.Error("nothing on the record says the park was started again")
	}

	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := turnlog.Read(c.Store.DataDir(), step.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	whole := ""
	for _, turn := range turns {
		whole += turn.Prompt + "\n" + turn.RawReply + "\n"
	}
	for _, want := range []string{"find one hostel in Kyoto", stopped, "the 14th of November", went} {
		if !strings.Contains(whole, want) {
			t.Errorf("the worker's own log does not carry %q", want)
		}
	}
}

func TestASteerTakesUpAParkTheLoopLeftStanding(t *testing.T) {
	const stopped = "The Kyoto listings all want a date before they will price."
	const noted = "It is waiting on a date before it can price anything."
	const went = "With the 14th: Paper Hostel, ¥4,200 a bed."
	c := loop(t,
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},
		model.MockRule{When: `parked acts="0"`, Times: 1, Reply: noted},
		model.MockRule{When: "<brief>\nFind a hostel", Unless: "14th of November",
			Times: 1, Reply: stopped},

		model.MockRule{When: "14th of November", Times: 1, Reply: went},
	)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the loop to have its say about the park", func() bool {
		artifacts, err := c.Store.ListArtifacts(span.ID)
		if err != nil {
			return false
		}
		for _, artifact := range artifacts {
			if strings.Contains(artifact.Body, noted) {
				return true
			}
		}
		return false
	})
	if status := spanStatus(t, c, span.ID); status != store.TaskOpen {
		t.Fatalf("span = %s with a park standing under it", status)
	}

	if !c.Steer(worker.ID, "the 14th of November") {
		t.Fatal("the standing park could not be steered — something else ended it")
	}
	waitUntil(t, "the steered worker to carry on", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && strings.Contains(step.Summary, "¥4,200")
	})
	c.Wait()

	if !recorded(t, c, EventWorkerResumed) {
		t.Error("nothing on the record says the park was started again")
	}
	steps, err := c.Store.ListSteps(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	workers := 0
	for _, step := range steps {
		if spawned, _ := step.Meta[runner.MetaSpawned].(bool); spawned {
			workers++
		}
	}
	if workers != 1 {
		t.Fatalf("workers = %d — the steer built a second one instead of going on", workers)
	}
}

func TestAWorkerThatIsWorkingTakesTheProfileOffAParkedOne(t *testing.T) {
	const walled = "supplier.example wants a sign-in I do not have."
	fake := browser.NewFake()
	c := loopWith(t, fake,

		model.MockRule{When: "read the order page", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"The order page","brief":"read supplier.example/order"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Unless: "parked acts=",
			Times: 1, Reply: "On it."},
		model.MockRule{When: "parked acts=", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Try again","brief":"go back to supplier.example/order"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Trying again."},

		model.MockRule{When: "<brief>\nThe order page", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url":"https://supplier.example/order","why":"the order form"}`)},
		model.MockRule{When: "<brief>\nThe order page", Times: 1, Reply: walled},
		model.MockRule{When: "<brief>\nTry again", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url":"https://supplier.example/order","why":"back to the form"}`)},
		model.MockRule{When: "<brief>\nTry again", Times: 1, Reply: "Still walled."},
	)
	span, err := c.Store.CreateTask("read the order page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	first := waitForWorker(t, c, span.ID)
	waitUntil(t, "the first worker to park holding its page", func() bool {
		step, err := c.Store.GetStep(first.ID)
		if err != nil || step.Status != store.StepParked {
			return false
		}
		_, holding := runner.Kept(step)
		return holding
	})
	c.Wait()

	after, err := c.Store.GetStep(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, holding := runner.Kept(after); holding {
		t.Error("the parked worker is still holding the browser a working one wanted")
	}
	if !recorded(t, c, runner.EventBrowserYielded) {
		t.Fatal("nothing on the record says the parked browser was yielded")
	}
	yielded := eventPayload(t, c, span.ID, runner.EventBrowserYielded)
	if !strings.Contains(yielded, runner.ReasonYielded) {
		t.Errorf("browser.yielded = %s", yielded)
	}

	if after.Status != store.StepParked && after.Status != store.StepDone {
		t.Errorf("the yield changed the park to %s", after.Status)
	}

	if len(fake.Sessions()) != 1 {
		t.Errorf("sessions = %d — the yield cost a boot", len(fake.Sessions()))
	}
}

func TestAParkNobodySteersIsRetiredByTheClock(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "the page never answered")

	c.Tick(context.Background(), time.Now())
	if now, err := c.Store.GetStep(step.ID); err != nil || now.Status != store.StepParked {
		t.Fatalf("the park was retired inside its window: %s (%v)", now.Status, err)
	}

	c.Tick(context.Background(), time.Now().Add(DefaultParkExpiry+time.Minute))
	retired, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retired.Status != store.StepDone {
		t.Fatalf("the expired park is %s", retired.Status)
	}
	if !strings.Contains(retired.Summary, "never answered") {
		t.Errorf("the retired park lost its last word: %q", retired.Summary)
	}
	payload := eventPayload(t, c, span.ID, EventStepRetired)
	if !strings.Contains(payload, RetiredExpiry) || !strings.Contains(payload, `"age"`) {
		t.Errorf("step.retired = %s", payload)
	}

	c.Wait()
	if status := spanStatus(t, c, span.ID); status != store.TaskClosed {
		t.Fatalf("span = %s once the expiry took the last thing moving under it", status)
	}
}

func TestTheParkWindowIsTheEnvironmentsToSet(t *testing.T) {
	if parkExpiry() != DefaultParkExpiry {
		t.Errorf("window = %s with nothing set", parkExpiry())
	}
	t.Setenv(EnvParkExpiry, "90m")
	if parkExpiry() != 90*time.Minute {
		t.Errorf("window = %s, want 90m", parkExpiry())
	}
	t.Setenv(EnvParkExpiry, "whenever")
	if parkExpiry() != DefaultParkExpiry {
		t.Errorf("window = %s on an unreadable value", parkExpiry())
	}
}

func TestAParkHoldsItsSpanOpenUntilItExpires(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "stopped halfway")
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: span.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "I have got as far as the order page.",
	}); err != nil {
		t.Fatal(err)
	}

	if status := spanStatus(t, c, span.ID); status != store.TaskOpen {
		t.Fatalf("span = %s — a worker a steer could take up did not hold it open", status)
	}

	if err := c.Store.SetStepMeta(step.ID, map[string]any{
		store.MetaParkedAt: time.Now().Add(-2 * DefaultParkExpiry).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if status := spanStatus(t, c, span.ID); status != store.TaskClosed {
		t.Fatalf("span = %s — a park nobody can steer any more held it open", status)
	}
	c.Tick(context.Background(), time.Now())
	c.Wait()
	retired, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retired.Status != store.StepDone {
		t.Fatalf("the park outlived its expiry: %s", retired.Status)
	}
	if !strings.Contains(retired.ResultDetail, RetiredExpiry) {
		t.Errorf("result detail = %q", retired.ResultDetail)
	}

	if c.Steer(step.ID, "carry on") {
		t.Error("a retired park was steered")
	}
}

func TestCancellingASpanRetiresItsParksToo(t *testing.T) {
	c := loop(t)
	span, step := aParkedWorker(t, c, "halfway through the checkout")

	if _, err := c.Cancel(span.ID); err != nil {
		t.Fatal(err)
	}
	retired, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retired.Status != store.StepParked && retired.Status != store.StepDone {
		t.Fatalf("the park is %s", retired.Status)
	}
	if retired.Status == store.StepParked {
		t.Fatal("the park outlived the span the owner called off")
	}
	if !strings.Contains(retired.Summary, "halfway through") {
		t.Errorf("the retired park lost its last word: %q", retired.Summary)
	}
}

func aParkedWorker(t *testing.T, c *Core, said string) (store.Task, store.Step) {
	t.Helper()
	span, err := c.Store.CreateTask("read the order page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "The order page",
		Brief: "read supplier.example/order",
		Meta:  map[string]any{runner.MetaSpawned: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(step.ID); err != nil || !claimed {
		t.Fatalf("the step could not be claimed: %v", err)
	}
	parked, err := c.Store.ParkStep(step.ID, said, time.Now())
	if err != nil || !parked {
		t.Fatalf("the step could not be parked: %v", err)
	}
	return span, step
}

func TestAWorkerWhoseModelCallFailsFailsItsStepRatherThanParking(t *testing.T) {
	const brief = "read the page nobody scripted"

	c := unscripted(t, "<brief>\nThe page",
		model.MockRule{When: "open the page", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"The page","brief":"`+brief+`"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "On it."},
	)
	span, err := c.Store.CreateTask("open the page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to fail on the call", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status == store.StepFailed
	})
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step.Summary, "would not come back") {
		t.Errorf("the failed worker says %q for itself", step.Summary)
	}
	if class, _ := step.Meta["failureClass"].(string); class == "" {
		t.Errorf("the step carries no failure class: %v", step.Meta)
	}

	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, "could not get that far") {
		t.Errorf("the loop was handed %q", block)
	}
	if strings.Contains(workerBlock(t, c, worker.ID), "parked") {
		t.Error("a broken worker was handed to the loop as a park")
	}
}

func unscripted(t *testing.T, window string, rules ...model.MockRule) *Core {
	t.Helper()
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	models := model.NewRegistry(nil)
	models.MockRules = append(rules,
		writesRecord(theWrittenOnePager),
		model.MockRule{When: "You are errata-agent", Unless: window,
			Reply: "Nothing to do here."})
	c := New(db, models, browser.NewFake())
	t.Cleanup(c.Wait)
	return c
}

func TestAParkedHoldIsNotOnTheClock(t *testing.T) {
	c := loop(t)
	_, step := aParkedWorker(t, c, "holding the order page")
	if n := c.Runner.ReapKept(context.Background(), time.Now().Add(time.Hour).UTC()); n != 0 {
		t.Fatalf("the reaper took %d parked holds an hour on", n)
	}
	after, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.StepParked {
		t.Fatalf("step = %s, want it still parked", after.Status)
	}
}
