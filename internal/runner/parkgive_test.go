package runner

import (
	"context"
	"testing"
	"time"

	"errata-agent/internal/browser"
)

type openResult struct {
	run     *browserRun
	failure *stepFailure
}

func TestAWorkerThatParksWhileAnotherWaitsHandsItTheWritableBrowser(t *testing.T) {
	s := copyingStep(t)
	one := 1
	s.runner.Copies = &one

	checkout := claimed(t, s, "Hold the checkout")
	held, failure := s.open(t, t.Context(), checkout)
	if failure != nil || browser.IsCopy(held.session) {
		t.Fatalf("the checkout worker did not get the writable browser (%v)", failure)
	}
	reader := claimed(t, s, "Read the timetable")
	reading, failure := s.open(t, t.Context(), reader)
	if failure != nil || !browser.IsCopy(reading.session) {
		t.Fatalf("the reader did not get the one copy (%v)", failure)
	}

	fare := claimed(t, s, "Price the fare")
	done := make(chan openResult, 1)
	go func() {
		run, failure := s.open(t, t.Context(), fare)
		done <- openResult{run, failure}
	}()
	waitFor(t, "the fare worker to wait for the writable browser", func() bool {
		waiting := s.fake.Waiting(browser.AgentProfile)
		return len(waiting) == 1 && waiting[0] == fare.ID
	})

	held.parked = true
	held.close(t.Context())

	var got openResult
	select {
	case got = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the fare worker is still waiting after the checkout worker parked")
	}
	if got.failure != nil {
		t.Fatal(got.failure.Summary)
	}
	defer got.run.close(context.Background())
	if browser.IsCopy(got.run.session) {
		t.Error("the fare worker got a copy, not the browser the parked worker gave up")
	}
	parked, err := s.store.GetStep(checkout.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, holding := Kept(parked); holding {
		t.Error("the parked worker kept the browser a waiting one wanted")
	}
	yielded := payloads(t, s.store, EventBrowserYielded)
	if len(yielded) != 1 || yielded[0]["to"] != fare.ID || yielded[0]["step"] != checkout.ID {
		t.Errorf("browser.yielded = %v, want the checkout worker's browser given to %s",
			yielded, fare.ID)
	}

	reading.close(t.Context())
	again, failure := s.open(t, t.Context(), parked)
	if failure != nil {
		t.Fatalf("the parked worker could not open a browser once steered: %s", failure.Summary)
	}
	defer again.close(context.Background())
	for _, event := range payloads(t, s.store, EventBrowserReattached) {
		if event["step"] == checkout.ID {
			t.Errorf("the steered worker reattached to %v, which it gave up", event["session"])
		}
	}
}
