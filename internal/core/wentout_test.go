package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

type refusing struct {
	mu      sync.Mutex
	refuse  bool
	err     error
	carried []notify.Moment
}

func (r *refusing) Say(moment notify.Moment) { _ = r.Deliver(moment) }

func (r *refusing) Deliver(moment notify.Moment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refuse {
		if r.err != nil {
			return r.err
		}
		return errRefused
	}
	r.carried = append(r.carried, moment)
	return nil
}

func (r *refusing) bodies() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []string{}
	for _, moment := range r.carried {
		if moment.Kind == notify.KindMessage {
			out = append(out, moment.Body)
		}
	}
	return out
}

func (r *refusing) allow() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = false
}

type refusal struct{ string }

func (r refusal) Error() string { return r.string }

var errRefused = refusal{"the sandbox will not carry it"}

func carries(c *Core, refuse bool) *refusing {
	channel := &refusing{refuse: refuse}
	c.Push = notify.Fan{Channels: []notify.Channel{channel}}
	c.Runner.Push = c.Push
	return channel
}

func finishing(summary string) []model.MockRule {
	return telling("You are errata-agent", summary)
}

func TestALongAnswerGoesWholeInParts(t *testing.T) {

	items := []string{}
	for _, hotel := range []string{"vesta", "kabuki", "nikko"} {
		items = append(items, "The "+hotel+" — https://example.com/"+hotel+" — "+
			strings.Repeat("a room, a desk, a pool, and a concierge who answers. ", 14))
	}
	answer := strings.Join(items, "\n")
	parts := notify.Parts(answer, notify.MaxBody)
	if len(parts) < 2 {
		t.Fatalf("the answer did not divide: %d part(s)", len(parts))
	}
	joined := ""
	for _, part := range parts {
		if len(part) > notify.MaxBody {
			t.Errorf("a part is %d bytes", len(part))
		}
		joined += part
	}

	for _, hotel := range []string{"vesta", "kabuki", "nikko"} {
		if !strings.Contains(joined, "https://example.com/"+hotel) {
			t.Errorf("the link for %s did not go out", hotel)
		}
	}
}

func TestOnlyTheWordsTheTurnWroteGoOut(t *testing.T) {
	const ask = "find me a hotel in san francisco that might try a concierge AI"
	const report = "Hotel Vesta, 55 5th St — https://example.com/vesta\n" +
		"Who to ask: the GM, +1 415 555 0143, gm@example.com"
	c := loop(t, telling("You are errata-agent",
		"Hotel Vesta is the one to try.\n\n"+report)...)
	said := hears(c)
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	body := said.body(notify.KindMessage)
	if !strings.HasPrefix(body, "Hotel Vesta is the one to try.") {
		t.Errorf("the lead is not the first line:\n%s", body)
	}
	if !strings.Contains(body, "gm@example.com") {
		t.Errorf("the deliverable did not go out whole:\n%s", body)
	}

	if strings.Contains(body, "Pool, spa") {
		t.Errorf("evidence nobody delivered went out:\n%s", body)
	}

	if strings.Contains(body, "One that fits") {
		t.Errorf("the summary went out beside the deliverable:\n%s", body)
	}
}

func TestSeveralDeliverablesGoInTheOrderTheyWereWritten(t *testing.T) {
	const ask = "write me a note to the hotel and tell me who to send it to"
	c := loop(t, telling("You are errata-agent",
		"Hello — we build a concierge agent.\n\nThe GM: gm@example.com")...)
	said := hears(c)
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	body := said.body(notify.KindMessage)
	note, contact := strings.Index(body, "Hello —"), strings.Index(body, "The GM")
	if note < 0 || contact < 0 {
		t.Fatalf("both deliverables did not go out:\n%s", body)
	}
	if note > contact {
		t.Errorf("they went out in the wrong order:\n%s", body)
	}
}

func TestTheWordsTheRunWroteAreTheArtifactAndWhatWentOut(t *testing.T) {
	const ask = "what does the RFC say MUST means?"
	c := loop(t, finishing("It means an absolute requirement of the specification.")...)
	channel := carries(c, false)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()

	named := ""
	for _, event := range mustEvents(t, c, taskID) {
		var payload struct {
			Artifact string `json:"artifact"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		switch event.Type {
		case EventTaskClosed:
			t.Errorf("task.closed was written: %s", event.Payload)
		case runner.EventStepTold:
			named = payload.Artifact
		}
	}
	if status := spanStatus(t, c, taskID); status != store.TaskClosed {
		t.Errorf("span = %s, want it read as over", status)
	}
	if named == "" {
		t.Fatal("step.told names no artifact")
	}

	artifacts, err := c.Store.ListArtifacts(taskID)
	if err != nil {
		t.Fatal(err)
	}
	body := ""
	for _, a := range artifacts {
		if a.ID == named {
			body = a.Body
		}
	}
	if body == "" {
		t.Fatalf("%q is no artifact of this task: %+v", named, artifacts)
	}
	if bodies := channel.bodies(); len(bodies) != 1 || bodies[0] != body {
		t.Errorf("what was carried = %q, want %q", channel.bodies(), body)
	}

	answer, err := Answer(c.Store, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if answer != body {
		t.Errorf("Answer = %q, want %q", answer, body)
	}
}

type shutOut struct{ status int }

func (s shutOut) Error() string   { return fmt.Sprintf("twilio answered %d", s.status) }
func (s shutOut) Permanent() bool { return s.status == 401 || s.status == 403 }

func TestARefusedMessageLeavesTheWorkOpenAndIsNotHeld(t *testing.T) {
	c := loop(t, finishing("The garden-side room is $44.20 for the two nights.")...)
	channel := carries(c, true)
	task, err := c.Store.CreateTask("what does the room cost", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if got := channel.bodies(); len(got) != 0 {
		t.Fatalf("the transport refused and yet carried %q", got)
	}

	after, err := c.Store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.TaskOpen {
		t.Errorf("task = %s, want open — it closed over an answer nobody got", after.Status)
	}

	channel.allow()
	c.Tick(context.Background(), c.now())
	if got := channel.bodies(); len(got) != 0 {
		t.Errorf("the tick pushed stale text at the owner: %q", got)
	}
}
