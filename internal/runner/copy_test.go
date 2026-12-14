package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

func copyingStep(t *testing.T) *scripted {
	t.Helper()
	s := scriptedStep(t, warmBrief, warmScript()...)
	s.fake.OneAtATime, s.fake.Copies = true, true
	return s
}

func claimed(t *testing.T, s *scripted, title string) store.Step {
	t.Helper()
	step := s.another(t, title)
	if ok, err := s.store.ClaimStep(step.ID); err != nil || !ok {
		t.Fatalf("claim %s: %v", step.ID, err)
	}
	fresh, err := s.store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

// parkHolding opens a browser for step and parks the step holding it.
func parkHolding(t *testing.T, s *scripted, step store.Step) *browserRun {
	t.Helper()
	run, failure := s.open(t, t.Context(), step)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	run.parked = true
	run.close(t.Context())
	if parked, err := s.store.ParkStep(step.ID, "waiting on the owner's yes", time.Now()); err != nil || !parked {
		t.Fatalf("park %s: %v", step.ID, err)
	}
	return run
}

func stepMeta(t *testing.T, s *scripted, id, key string) any {
	t.Helper()
	step, err := s.store.GetStep(id)
	if err != nil {
		t.Fatal(err)
	}
	return step.Meta[key]
}

func TestTwoWorkersOpeningAtOnceBothGetABrowser(t *testing.T) {
	s := copyingStep(t)
	steps := []store.Step{claimed(t, s, "Hold the checkout"), claimed(t, s, "Read the fare")}

	type result struct {
		run     *browserRun
		failure *stepFailure
	}
	done := make(chan result, len(steps))
	start := make(chan struct{})
	for _, step := range steps {
		go func(step store.Step) {
			<-start
			run, failure := s.open(t, t.Context(), step)
			done <- result{run, failure}
		}(step)
	}
	close(start)
	runs := []*browserRun{}
	for range steps {
		select {
		case got := <-done:
			if got.failure != nil {
				t.Fatalf("an open failed: %s", got.failure.Summary)
			}
			runs = append(runs, got.run)
		case <-time.After(3 * time.Second):
			t.Fatal("an open is still waiting: two workers at once did not both get a browser")
		}
	}
	defer func() {
		for _, run := range runs {
			run.close(context.Background())
		}
	}()

	kinds := map[string]int{}
	for _, step := range steps {
		kind, _ := stepMeta(t, s, step.ID, MetaBrowserKind).(string)
		kinds[kind]++
	}
	if kinds[BrowserWritable] != 1 || kinds[BrowserReadCopy] != 1 {
		t.Errorf("browser kinds = %v, want one writable and one read copy", kinds)
	}
	if waits := eventsOfType(t, s.store, EventBrowserWaited); len(waits) != 0 {
		t.Errorf("browser.waited = %d: a worker waited while a copy was free", len(waits))
	}
	copied := payloads(t, s.store, EventBrowserCopied)
	if len(copied) != 1 || copied[0]["from"] == nil || copied[0]["bytes"] == nil ||
		copied[0]["copyMs"] == nil {
		t.Errorf("browser.copied = %v, want one with its source, size and copy time", copied)
	}
	opened := opens(t, s)
	if len(opened) != 2 || (opened[0]["copy"] == true) == (opened[1]["copy"] == true) {
		t.Errorf("browser.opened = %v, want one on a copy", opened)
	}
	for _, run := range runs {
		says := strings.Contains(run.opening, prompts.BrowserReadCopy)
		if says != browser.IsCopy(run.session) {
			t.Errorf("the opening of a browser (copy %v) says it is a copy: %v\n%s",
				browser.IsCopy(run.session), says, run.opening)
		}
	}
}

func TestAReadCopyClosesWhenItsWorkerFinishesAndNeverStandsWarm(t *testing.T) {
	s := copyingStep(t)
	holder, err := s.fake.Open(t.Context(), browser.AgentProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())

	run, failure := s.open(t, t.Context(), s.step)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	if !browser.IsCopy(run.session) {
		t.Fatal("the worker did not get a read copy while the writable browser was held")
	}
	run.drove = true
	run.close(t.Context())

	if s.fake.OpenCopies() != 0 {
		t.Errorf("%d copies open after the worker finished", s.fake.OpenCopies())
	}
	if warmed := eventsOfType(t, s.store, EventBrowserWarmed); len(warmed) != 0 {
		t.Error("a read copy was kept warm")
	}
	closed := payloads(t, s.store, EventBrowserClosed)
	if len(closed) != 1 || closed[0]["copy"] != true || closed[0]["reason"] != ReasonFinished {
		t.Errorf("browser.closed = %v, want the copy closed as finished", closed)
	}
	if kind := stepMeta(t, s, s.step.ID, MetaBrowserKind); kind != "" {
		t.Errorf("the finished step still says it holds a %v", kind)
	}
}

func TestAParkedWorkerKeepsItsPageWhenANewcomerCanHaveACopy(t *testing.T) {
	s := copyingStep(t)
	checkout := claimed(t, s, "Hold the checkout")
	parkHolding(t, s, checkout)

	fare := claimed(t, s, "Read the fare")
	run, failure := s.open(t, t.Context(), fare)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	defer run.close(context.Background())

	if !browser.IsCopy(run.session) {
		t.Error("the newcomer took the parked worker's writable browser while a copy was free")
	}
	parked, err := s.store.GetStep(checkout.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, holding := Kept(parked); !holding {
		t.Error("the parked worker lost its page")
	}
	if yielded := eventsOfType(t, s.store, EventBrowserYielded); len(yielded) != 0 {
		t.Errorf("browser.yielded = %d", len(yielded))
	}
}

func TestAParkedCopyGivesWayWhenEveryCopyIsOpen(t *testing.T) {
	s := copyingStep(t)
	one := 1
	s.runner.Copies = &one
	holder, err := s.fake.Open(t.Context(), browser.AgentProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())

	first := claimed(t, s, "Read the first fare")
	parked := parkHolding(t, s, first)
	if !browser.IsCopy(parked.session) {
		t.Fatal("the first worker did not get a copy")
	}

	second := claimed(t, s, "Read the second fare")
	run, failure := s.open(t, t.Context(), second)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	defer run.close(context.Background())
	if !browser.IsCopy(run.session) {
		t.Error("the second worker did not get a copy")
	}
	if parked.session.(*browser.FakeSession).Closed() != 1 {
		t.Error("the parked worker's copy was not closed for the live one")
	}
	after, err := s.store.GetStep(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, holding := Kept(after); holding {
		t.Error("the parked worker still holds a copy")
	}
	yielded := payloads(t, s.store, EventBrowserYielded)
	if len(yielded) != 1 || yielded[0]["to"] != second.ID {
		t.Errorf("browser.yielded = %v", yielded)
	}
	if warmed := eventsOfType(t, s.store, EventBrowserWarmed); len(warmed) != 0 {
		t.Error("a yielded copy was kept warm")
	}
}
