package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

type opening struct {
	session browser.Session
	err     error
}

// queueFor opens the agent profile as who, on its own goroutine, and returns
// once the fake lists who as waiting or the open has returned.
func queueFor(t *testing.T, fake *browser.Fake, who string, queued func()) chan opening {
	t.Helper()
	done := make(chan opening, 1)
	go func() {
		session, err := fake.Open(browser.Claiming(t.Context(), who, queued),
			browser.AgentProfile)
		done <- opening{session, err}
	}()
	waitFor(t, who+" to queue for the profile", func() bool {
		if len(done) > 0 {
			return true
		}
		for _, waiting := range fake.Waiting(browser.AgentProfile) {
			if waiting == who {
				return true
			}
		}
		return false
	})
	return done
}

func opened(t *testing.T, done chan opening, who string) browser.Session {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("%s's open failed: %v", who, got.err)
		}
		return got.session
	case <-time.After(5 * time.Second):
		t.Fatalf("%s is still waiting for the profile", who)
		return nil
	}
}

func stillWaiting(t *testing.T, done chan opening, who string) {
	t.Helper()
	select {
	case got := <-done:
		t.Fatalf("%s took the profile out of turn (err %v)", who, got.err)
	case <-time.After(50 * time.Millisecond):
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func payloads(t *testing.T, db *store.Store, eventType string) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, event := range eventsOfType(t, db, eventType) {
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if event.StepID != nil {
			payload["step"] = *event.StepID
		}
		out = append(out, payload)
	}
	return out
}

func warmStep(t *testing.T) *scripted {
	t.Helper()
	s := scriptedStep(t, warmBrief, warmScript()...)
	s.fake.OneAtATime = true
	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("the first step landed %s: %s", status, summary)
	}
	if len(eventsOfType(t, s.store, EventBrowserWarmed)) != 1 {
		t.Fatal("the first step left no warm browser")
	}
	return s
}

func (s *scripted) open(t *testing.T, ctx context.Context, step store.Step) (*browserRun, *stepFailure) {
	t.Helper()
	caller := &Caller{Store: s.store, Models: s.runner.Models,
		LogPath: s.runner.logPathOf(step), StepID: step.ID}
	return s.runner.openBrowser(ctx, s.task, step, caller, ids(s.task.ID, step.ID),
		s.runner.secretsFor(step.ID), &Trail{})
}

func TestAQueuedWorkerGoesBeforeANewcomerToTheWarmBrowser(t *testing.T) {
	s := warmStep(t)
	warm := s.fake.Sessions()[0]

	queued := queueFor(t, s.fake, "step-queued", nil)
	if session, _, took := s.runner.takeWarm(t.Context(), s.fake,
		ids(s.task.ID, "step-newcomer")); took {
		t.Fatalf("the newcomer took the warm browser %s while a worker was queued",
			SessionIDOf(session))
	}
	if warm.Closed() != 1 {
		t.Errorf("the warm browser was closed %d times", warm.Closed())
	}
	first := opened(t, queued, "the queued worker")

	newcomer := queueFor(t, s.fake, "step-newcomer", nil)
	stillWaiting(t, newcomer, "the newcomer")
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	opened(t, newcomer, "the newcomer")

	yielded := payloads(t, s.store, EventBrowserYielded)
	if len(yielded) != 1 || yielded[0]["to"] != "step-queued" || yielded[0]["warm"] != true ||
		yielded[0]["session"] != warm.SessionID() {
		t.Errorf("browser.yielded = %v, want one naming the queued worker", yielded)
	}
}

func TestAWarmBrowserGivesWayToAWorkerThatQueues(t *testing.T) {
	s := warmStep(t)
	warm := s.fake.Sessions()[0]

	queued := queueFor(t, s.fake, "step-queued", func() {
		s.runner.giveWay(context.Background(), s.fake)
	})
	opened(t, queued, "the queued worker")
	if warm.Closed() != 1 {
		t.Errorf("the warm browser was closed %d times", warm.Closed())
	}
	closed := payloads(t, s.store, EventBrowserClosed)
	if len(closed) != 1 || closed[0]["reason"] != ReasonYielded {
		t.Errorf("browser.closed = %v, want one closed to yield", closed)
	}
	yielded := payloads(t, s.store, EventBrowserYielded)
	if len(yielded) != 1 || yielded[0]["to"] != "step-queued" {
		t.Errorf("browser.yielded = %v", yielded)
	}
}

func TestAFinishingWorkerHandsItsBrowserToAQueuedOneInsteadOfKeepingItWarm(t *testing.T) {
	s := scriptedStep(t, warmBrief, warmScript()...)
	s.fake.OneAtATime = true
	run, failure := s.open(t, t.Context(), s.step)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	queued := queueFor(t, s.fake, "step-queued", nil)
	run.close(t.Context())
	opened(t, queued, "the queued worker")

	if warmed := eventsOfType(t, s.store, EventBrowserWarmed); len(warmed) != 0 {
		t.Errorf("browser.warmed = %d while a worker was queued", len(warmed))
	}
	yielded := payloads(t, s.store, EventBrowserYielded)
	if len(yielded) != 1 || yielded[0]["to"] != "step-queued" || yielded[0]["step"] != s.step.ID {
		t.Errorf("browser.yielded = %v", yielded)
	}
}

func TestAWarmReuseWritesNoSecondWait(t *testing.T) {
	s := scriptedStep(t, warmBrief, warmScript()...)
	s.fake.OneAtATime = true
	holder, err := s.fake.Open(t.Context(), browser.AgentProfile)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		run     *browserRun
		failure *stepFailure
	}
	done := make(chan result, 1)
	go func() {
		run, failure := s.open(t, t.Context(), s.step)
		done <- result{run, failure}
	}()
	waitFor(t, "the first step to queue", func() bool {
		return len(s.fake.Waiting(browser.AgentProfile)) == 1
	})
	time.Sleep(20 * time.Millisecond)
	if err := holder.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := <-done
	if first.failure != nil {
		t.Fatal(first.failure.Summary)
	}
	first.run.close(t.Context())

	second := s.another(t, "Read the lead times")
	run, failure := s.open(t, t.Context(), second)
	if failure != nil {
		t.Fatal(failure.Summary)
	}
	defer run.close(t.Context())
	if both := opens(t, s); len(both) != 2 || both[1]["warm"] != true {
		t.Fatalf("browser.opened = %v, want the second on the warm browser", both)
	}

	waits := payloads(t, s.store, EventBrowserWaited)
	if len(waits) != 1 {
		t.Fatalf("browser.waited = %v, want the first step's wait alone", waits)
	}
	if waits[0]["step"] != s.step.ID || waits[0]["outcome"] != WaitOpened ||
		waits[0]["for"] != SessionIDOf(holder) {
		t.Errorf("browser.waited = %v", waits[0])
	}
}

func TestAWorkerThatStopsWhileQueuedRecordsItsWaitOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome string
		stop    func(context.Context) (context.Context, context.CancelFunc)
	}{
		{"out of time", WaitFailed, func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 100*time.Millisecond)
		}},
		{"cancelled", WaitCancelled, func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(100*time.Millisecond, cancel)
			return ctx, cancel
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scriptedStep(t, warmBrief, warmScript()...)
			s.fake.OneAtATime = true
			holder, err := s.fake.Open(t.Context(), browser.AgentProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close(context.Background())

			caller := &Caller{Store: s.store, Models: s.runner.Models,
				LogPath: s.runner.logPathOf(s.step), StepID: s.step.ID}
			set := s.runner.tools(s.task.ID, s.step.ID)
			hands := s.runner.OpenHands(s.task, s.step, caller, set,
				s.runner.secretsFor(s.step.ID), prompts.AgentSystem(), schema.Worker)
			ctx, cancel := tc.stop(t.Context())
			defer cancel()
			_, _, err = hands.Run(ctx, model.FunctionCall{ID: "c1", Name: schema.BrowserOpenTool,
				Arguments: json.RawMessage(
					`{"url":"https://supplier.example/order","why":"the order form"}`)})
			if err == nil {
				t.Fatal("the open succeeded while another session held the profile")
			}

			waits := payloads(t, s.store, EventBrowserWaited)
			if len(waits) != 1 {
				t.Fatalf("browser.waited = %v, want one", waits)
			}
			if waits[0]["outcome"] != tc.outcome || waits[0]["for"] != SessionIDOf(holder) {
				t.Errorf("browser.waited = %v, want outcome %s behind %s", waits[0],
					tc.outcome, SessionIDOf(holder))
			}
			if ms, _ := waits[0]["ms"].(float64); ms < 50 {
				t.Errorf("browser.waited ms = %v", waits[0]["ms"])
			}
			if len(s.fake.Waiting(browser.AgentProfile)) != 0 {
				t.Error("the stopped worker is still in the queue")
			}

			turns, err := turnlog.Read(s.dir, caller.LogPath)
			if err != nil {
				t.Fatal(err)
			}
			logged := false
			for _, turn := range turns {
				if turn.ToolName == schema.BrowserOpenTool &&
					strings.Contains(turn.ToolOutput, "would not open") {
					logged = true
				}
			}
			if !logged {
				t.Errorf("the turn log has no line for the failed open: %+v", turns)
			}
		})
	}
}
