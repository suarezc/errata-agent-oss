package server

import (
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const theFailedStepBrief = "book the double room and confirm it"

const bookingFailed = "I could not book the double room: the confirm button on " +
	"the payment page never came back. Nothing is booked."

func TestARunThatCouldNotFinishClosesTheSpanInItsOwnWords(t *testing.T) {
	c := newClient(t, tellsAndEnds(theFailedStepBrief, bookingFailed,
		"Told them it could not be booked.")...)
	pushes := watchMoments(t, c)

	task := c.ingest(theFailedStepBrief)
	thread := c.waitFor(task.ID, "the span to close on what the run wrote",
		func(th core.Thread) bool {
			return th.Task.Status == store.TaskClosed
		})
	if len(thread.Steps) != 1 || thread.Steps[0].Status != store.StepDone {
		t.Fatalf("steps = %+v", thread.Steps)
	}

	for _, dead := range []string{core.EventReplanMade, core.EventRetryRefused,
		core.EventTaskStalledClosed} {
		if n := countEvents(thread.Events, dead); n != 0 {
			t.Errorf("%s = %d, want none", dead, n)
		}
	}
	if !eventTypes(thread.Events)[core.EventLoopSaid] {
		t.Fatalf("events = %v", sortedKeys(eventTypes(thread.Events)))
	}

	if eventTypes(thread.Events)[core.EventTaskClosed] {
		t.Errorf("task.closed was written: %v", sortedKeys(eventTypes(thread.Events)))
	}

	for _, turn := range c.turns("/tasks/" + task.ID + "/turns") {
		if strings.Contains(turn.Prompt, "Write the reply to the ask") {
			t.Errorf("something was paid to compose the ending:\n%s", turn.Prompt)
		}
	}

	closed := pushes.last(t)
	if closed.Kind != notify.KindMessage {
		t.Fatalf("the last moment = %+v — nothing reached the owner", closed)
	}
	if !strings.Contains(closed.Body, "book the double room") {
		t.Errorf("what reached the owner does not name the ask: %q", closed.Body)
	}
	answer, err := core.Answer(c.store, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "could not book the double room") {
		t.Errorf("the answer = %q", answer)
	}
	said := ""
	for _, a := range thread.Artifacts {
		if a.Kind == store.KindAnswer {
			said = a.ID
		}
	}

	body, err := c.store.GetArtifact(said)
	if err != nil || !strings.Contains(body.Body, "confirm button") {
		t.Errorf("the words the run wrote are not what went out: %v (%v)", body.Body, err)
	}
}

func TestAnAskIsATellAndTheRecordIsWhatWasSaid(t *testing.T) {
	const question = "Which card should I put the double room on?"
	c := newClient(t,
		model.MockRule{When: theFailedStepBrief, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+question+
				`","attach":null}]}`)},
		model.MockRule{When: theFailedStepBrief, Reply: "Waiting on which card."},
	)

	task := c.ingest(theFailedStepBrief)
	thread := c.waitFor(task.ID, "the question to reach the owner",
		func(th core.Thread) bool {
			return th.Task.Status == store.TaskClosed
		})
	if payloadOf(thread.Events, runner.EventStepTold) == nil {
		t.Error("nothing on the record says the owner was written to")
	}
	wrote := false
	for _, artifact := range thread.Artifacts {
		if strings.Contains(artifact.Body, "Which card") {
			wrote = true
		}
	}
	if !wrote {
		t.Errorf("the words are not on the record: %+v", thread.Artifacts)
	}

	answer, err := core.Answer(c.store, task.ID)
	if err != nil || answer != question {
		t.Errorf("the answer = %q (%v), want the words that went to the owner", answer, err)
	}
	ended := false
	for _, artifact := range thread.Artifacts {
		if artifact.Kind == store.KindDigest &&
			strings.Contains(artifact.Body, "Waiting on which card") {
			ended = true
		}
	}
	if !ended {
		t.Errorf("the words the run ended on are not on the record: %+v", thread.Artifacts)
	}
	c.core.Wait()
	after := c.thread(task.ID)

	if n := countEvents(after.Events, core.EventReplanMade); n != 0 {
		t.Errorf("replan.made = %d over a question, want none", n)
	}
	for _, e := range after.Events {
		if strings.Contains(e.Type, "refused") {
			t.Errorf("%s = %s — something ruled on a question that is the owner's",
				e.Type, e.Payload)
		}
	}
}

func (p *momentSpy) last(t *testing.T) notify.Moment {
	t.Helper()
	held := p.next(t)
	for {
		select {
		case moment := <-p.moments:
			held = moment
		case <-time.After(200 * time.Millisecond):
			return held
		}
	}
}
