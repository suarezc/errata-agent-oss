package runner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const warmBrief = "read the price list"

func warmScript() []model.MockRule {
	return []model.MockRule{
		{
			When: warmBrief, Unless: `name="browser_navigate"`,
			Call: model.Calls("browser_navigate", `{"url":"https://supplier.example/prices"}`),
		},
		{
			When:  `name="browser_navigate"`,
			Reply: "Read the prices.",
		},
	}
}

func (s *scripted) another(t *testing.T, title string) store.Step {
	t.Helper()
	step, err := s.store.AddStep(store.StepInput{
		TaskID: s.task.ID, Kind: store.KindWorker, Title: title, Brief: warmBrief,
	})
	if err != nil {
		t.Fatal(err)
	}
	return step
}

func opens(t *testing.T, s *scripted) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, event := range eventsOfType(t, s.store, EventBrowserOpened) {
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func TestTheNextBrowserStepTakesTheBrowserTheLastOneLeftStanding(t *testing.T) {
	s := scriptedStep(t, warmBrief, warmScript()...)
	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("the first step landed %s: %s", status, summary)
	}

	sessions := s.fake.Sessions()
	if len(sessions) != 1 || sessions[0].Closed() != 0 {
		t.Fatalf("sessions = %d, closed = %d — the browser was shut rather than kept warm",
			len(sessions), sessions[0].Closed())
	}
	warmed := eventsOfType(t, s.store, EventBrowserWarmed)
	if len(warmed) != 1 {
		t.Fatalf("browser.warmed = %d", len(warmed))
	}
	if !strings.Contains(string(warmed[0].Payload), `"warmUntil"`) {
		t.Errorf("the warm browser is held for no stated window: %s", warmed[0].Payload)
	}

	second := s.another(t, "Read the lead times")
	status, summary := s.runStep(t, second, true)
	if status != store.StepDone {
		t.Fatalf("the second step landed %s: %s", status, summary)
	}
	if len(s.fake.Sessions()) != 1 {
		t.Fatalf("sessions = %d — the second step booted a browser of its own",
			len(s.fake.Sessions()))
	}
	if got := sessions[0].Reattachments(); got != 1 {
		t.Errorf("reattachments = %d, want the second step's one", got)
	}
	if got := sessions[0].Drivers(); got != 2 {
		t.Errorf("sidecars = %d, want one per step: the connection is not what is kept", got)
	}

	both := opens(t, s)
	if len(both) != 2 {
		t.Fatalf("browser.opened = %d", len(both))
	}
	if both[0]["warm"] != false {
		t.Errorf("the first open says warm = %v", both[0]["warm"])
	}
	cold, ok := both[0]["ms"].(float64)
	if !ok {
		t.Fatalf("the first open recorded no ms: %v", both[0])
	}
	if both[1]["warm"] != true {
		t.Errorf("the second open says warm = %v", both[1]["warm"])
	}
	if _, ok := both[1]["ms"].(float64); !ok {
		t.Errorf("the second open recorded no ms: %v", both[1])
	}
	if saved, ok := both[1]["bootMs"].(float64); !ok || saved != cold {
		t.Errorf("the warm open says it saved %v, and the boot it stood in for cost %v",
			both[1]["bootMs"], cold)
	}

	cleared := 0
	for _, call := range sessions[0].Calls() {
		if strings.HasPrefix(call, TabsTool+" ") && strings.Contains(call, tabsList) {
			cleared++
		}
	}
	if cleared != 2 {
		t.Errorf("%d of the two steps put the browser back to its start page", cleared)
	}
}

func TestAWarmBrowserIsClosedWhenItsIdleHasPassed(t *testing.T) {
	t.Setenv(EnvWarmSeconds, "60")
	s := scriptedStep(t, warmBrief, warmScript()...)
	base := time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)
	s.runner.Now = func() time.Time { return base }

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("the step landed %s: %s", status, summary)
	}

	if reaped := s.runner.ReapWarm(t.Context(), base.Add(30*time.Second)); reaped != 0 {
		t.Errorf("the reaper closed %d browsers inside the idle window", reaped)
	}
	if s.fake.Sessions()[0].Closed() != 0 {
		t.Fatal("the warm browser was shut inside its window")
	}

	if reaped := s.runner.ReapWarm(t.Context(), base.Add(2*time.Minute)); reaped != 1 {
		t.Errorf("the reaper closed %d browsers past the idle window", reaped)
	}
	if s.fake.Sessions()[0].Closed() != 1 {
		t.Errorf("the browser was closed %d times", s.fake.Sessions()[0].Closed())
	}
	closed := eventsOfType(t, s.store, EventBrowserClosed)
	if len(closed) != 1 || !strings.Contains(string(closed[0].Payload), ReasonWarmExpired) {
		t.Errorf("browser.closed = %v, want one that says the idle had passed", closed)
	}

	second := s.another(t, "Read the lead times")
	if status, summary := s.runStep(t, second, true); status != store.StepDone {
		t.Fatalf("the second step landed %s: %s", status, summary)
	}
	if len(s.fake.Sessions()) != 2 {
		t.Errorf("sessions = %d, want a fresh one after the expiry", len(s.fake.Sessions()))
	}
}

func TestWithNoWarmWindowAStepShutsItsBrowser(t *testing.T) {
	t.Setenv(EnvWarmSeconds, "0")
	s := scriptedStep(t, warmBrief, warmScript()...)
	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("the step landed %s: %s", status, summary)
	}
	if s.fake.Sessions()[0].Closed() != 1 {
		t.Errorf("the browser was closed %d times with warm browsers off",
			s.fake.Sessions()[0].Closed())
	}
	if warmed := eventsOfType(t, s.store, EventBrowserWarmed); len(warmed) != 0 {
		t.Errorf("browser.warmed = %d with warm browsers off", len(warmed))
	}
}
