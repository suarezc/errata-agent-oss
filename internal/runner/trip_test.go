package runner

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/store"
	"errata-agent/internal/trips"
)

const capturedPage = `<html><head><title>Checkout</title></head><body>` +
	`<h1>Checkout</h1><script>window.beacon('hunter2-the-password')</script>` +
	`<input name="password" value="hunter2-the-password">` +
	`<p hidden>Declined by your card issuer</p>` +
	`<iframe src="/sign-in"></iframe></body></html>`

const capturedFrame = `<html><body><button>Continue with Email</button></body></html>`

func capturing(f *browser.Fake, url string) {
	f.ToolList = runCodeTools()
	f.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		code, _ := args["code"].(string)
		if name != RunCodeTool || !strings.Contains(code, "document.documentElement.outerHTML") {
			return mcp.CallResult{Text: "### Result\n" + name + " ran on the fake browser."}, nil
		}
		return mcp.CallResult{Text: pageEnvelope(trips.Page{
			URL: url, Title: "Checkout",
			Tabs: []trips.Tab{{URL: url, Title: "Checkout", Current: true},
				{URL: "https://supplier.example/help", Title: "Help"}},
			HTML:   capturedPage,
			Frames: []trips.Frame{{URL: url + "/sign-in", HTML: capturedFrame}},
			Styles: "body { font: 14px system-ui }",
			Text:   "Checkout",
		})}, nil
	}
}

func pageEnvelope(page trips.Page) string {
	body, _ := json.Marshal(page)
	out, _ := json.Marshal(map[string]any{
		"errata": true, "frame": "", "value": string(body),
	})
	return string(out)
}

func captured(t *testing.T, dir string) []trips.Trip {
	t.Helper()
	list, err := trips.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func holds(trip trips.Trip, name string) bool {
	for _, file := range trip.Files {
		if file == name {
			return true
		}
	}
	return false
}

const tripBrief = "get the order ready on the supplier's page"

func (s *scripted) capture(t *testing.T) string {
	t.Helper()
	session, err := s.fake.Open(t.Context(), browser.AgentProfile)
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := s.fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	defer toolbox.Close()
	return s.runner.captureTrip(t.Context(), tripCapture{
		task: s.task, step: s.step, kind: trips.KindNotOnPage,
		call:    &trips.Call{Name: "click", Arguments: `{"role":"textbox","name":"Quantity"}`},
		reason:  "the quantity box would not take 40",
		session: session, toolbox: toolbox,
	})
}

func TestATripKeepsTheWholeEnvironment(t *testing.T) {
	s := scriptedStep(t, tripBrief)
	capturing(s.fake, "https://supplier.example/order")

	if id := s.capture(t); id == "" {
		t.Fatal("nothing was captured")
	}
	list := captured(t, s.dir)
	if len(list) != 1 {
		t.Fatalf("bundles = %d, want the one trip: %+v", len(list), list)
	}
	trip := list[0]
	if trip.Kind != trips.KindNotOnPage {
		t.Errorf("trip = %s/%s, want the control the page did not have", trip.Kind, trip.Rule)
	}
	if trip.TaskID != s.task.ID || trip.StepID != s.step.ID {
		t.Errorf("the bundle does not say whose it is: %+v", trip)
	}
	for _, want := range []string{trips.FileTrip, trips.FileSnapshot,
		trips.FileScreenshot, trips.FilePage, trips.FileVisible} {
		if !holds(trip, want) {
			t.Errorf("the bundle has no %s: %v (%s)", want, trip.Files, trip.Note)
		}
	}
	if !holds(trip, "frames/0.html") {
		t.Errorf("the frame was not kept: %v", trip.Files)
	}

	if trip.URL != "https://supplier.example/order" || len(trip.Tabs) != 2 {
		t.Errorf("the bundle does not say where it was: %+v", trip)
	}
	if trip.Call == nil || !strings.Contains(trip.Call.Arguments, "Quantity") {
		t.Errorf("the call attempted is not on the trip: %+v", trip.Call)
	}

	if !strings.Contains(trip.Reason, "would not take 40") {
		t.Errorf("the reason is not on the trip: %q", trip.Reason)
	}
	if trip.Verdict != nil {
		t.Errorf("a verdict was written on the trip: %+v", trip.Verdict)
	}

	page := readTripFile(t, s.dir, trip.ID, trips.FilePage)
	if strings.Contains(page, "<script") {
		t.Error("the captured page still runs its own code")
	}
	if !strings.Contains(page, "font: 14px system-ui") {
		t.Error("the stylesheet was not inlined")
	}
	if !strings.Contains(page, "Declined by your card issuer") {
		t.Error("the hidden node is not in the DOM that was kept")
	}

	if visible := readTripFile(t, s.dir, trip.ID, trips.FileVisible); visible != "Checkout" {
		t.Errorf("visible.txt = %q", visible)
	}
	if events := eventsOfType(t, s.store, EventTripCaptured); len(events) != 1 {
		t.Errorf("trip.captured events = %d", len(events))
	}
}

func TestABundleCarriesNoSecret(t *testing.T) {
	s := scriptedStep(t, tripBrief)
	capturing(s.fake, "https://supplier.example/order")
	if _, err := s.store.SetNamedAccount("supplier.example", "supplier.example", "buyer@fernwood.example",
		"hunter2-the-password"); err != nil {
		t.Fatal(err)
	}

	s.capture(t)
	list := captured(t, s.dir)
	if len(list) != 1 {
		t.Fatalf("bundles = %d", len(list))
	}
	page := readTripFile(t, s.dir, list[0].ID, trips.FilePage)
	if strings.Contains(page, "hunter2-the-password") {
		t.Error("the password the run typed in is in the bundle")
	}
	if !strings.Contains(page, trips.Redacted) {
		t.Errorf("nothing was scrubbed at all:\n%s", page)
	}
}

func TestABundleCarriesNoSecretThisRunHandedOut(t *testing.T) {
	s := scriptedStep(t, tripBrief)
	capturing(s.fake, "https://supplier.example/order")

	s.runner.secretsFor(s.step.ID).Keep("hunter2-the-password")

	s.capture(t)
	list := captured(t, s.dir)
	if len(list) != 1 {
		t.Fatalf("bundles = %d", len(list))
	}
	page := readTripFile(t, s.dir, list[0].ID, trips.FilePage)
	if strings.Contains(page, "hunter2-the-password") {
		t.Error("a value this run handed out is in the bundle")
	}
	if !strings.Contains(page, SecretMask) {
		t.Errorf("nothing was scrubbed at all:\n%s", page)
	}
}

func TestTheSameTripTwiceInAMinuteIsCapturedOnce(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fake := browser.NewFake()
	capturing(fake, "https://supplier.example/order")
	session, err := fake.Open(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 4, 18, 0, 0, 0, time.UTC)
	r := &Runner{Store: db, Browser: fake, Now: func() time.Time { return at }}
	task, err := db.CreateTask("Order the units.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
		Title: "Order", Brief: "order it"})
	if err != nil {
		t.Fatal(err)
	}
	trip := func() string {
		return r.captureTrip(t.Context(), tripCapture{
			task: task, step: step, kind: trips.KindNotOnPage,
			call:    &trips.Call{Name: "click", Arguments: `{"name":"Place order"}`},
			reason:  "nothing on this page is the \"Place order\" button",
			session: session, toolbox: toolbox,
		})
	}
	if first := trip(); first == "" {
		t.Fatal("the first trip was not captured")
	}
	if again := trip(); again != "" {
		t.Errorf("the same trip was captured twice inside the minute: %s", again)
	}

	at = at.Add(2 * time.Minute)
	if later := trip(); later == "" {
		t.Error("a trip two minutes later was refused as a burst")
	}
	if list := captured(t, db.DataDir()); len(list) != 2 {
		t.Errorf("bundles = %d, want two", len(list))
	}

	id := r.captureTrip(t.Context(), tripCapture{
		task: task, step: step, kind: trips.KindNotOnPage,
		call:    &trips.Call{Name: "click", Arguments: `{"name":"Confirm booking"}`},
		reason:  "nothing on this page is the \"Confirm booking\" button",
		session: session, toolbox: toolbox,
	})
	if id == "" {
		t.Error("a different call on the same page was refused as a burst")
	}
}

func readTripFile(t *testing.T, dataDir, id, name string) string {
	t.Helper()
	path, err := trips.File(dataDir, id, name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
