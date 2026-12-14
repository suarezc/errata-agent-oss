package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
)

// typist keeps one indicator the way a channel does: a start while it shows and
// a stop while it does not are not seen, and a delivered message ends it.
type typist struct {
	mu     sync.Mutex
	on     bool
	refuse bool
	seen   []string
}

func (c *typist) Say(moment notify.Moment) { _ = c.Deliver(moment) }

func (c *typist) Deliver(notify.Moment) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refuse {
		return errors.New("the carrier refused the message")
	}
	c.on = false
	c.seen = append(c.seen, "said")
	return nil
}

func (c *typist) Compose(_ context.Context, writing bool, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if writing == c.on {
		return
	}
	c.on = writing
	if writing {
		c.seen = append(c.seen, "typing:"+why)
		return
	}
	c.seen = append(c.seen, "stopped:"+why)
}

func (c *typist) typed() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.seen, " ")
}

func composer(c *Core) *typist {
	watching := &typist{}
	c.Push = notify.Fan{Channels: []notify.Channel{watching}}
	c.Runner.Push = c.Push
	return watching
}

const searching = `{"query":"the 9:40 to Boston","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`

func TestARunThatOnlySearchesNeverTypes(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "You are errata-agent", Times: 1,
			Call: model.Calls(schema.SearchRecord, searching)},
		model.MockRule{When: "You are errata-agent", Times: 1, Reply: ""})
	watching := composer(c)

	if _, err := c.Inbound(context.Background(), "whatsapp",
		"what did we book last time?"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if typed := watching.typed(); typed != "" {
		t.Fatalf("typing ran as %q", typed)
	}
}

func TestAStreamedTellTypesBeforeItIsSent(t *testing.T) {
	c := loop(t, telling("You are errata-agent", "Booked the 9:40 to Boston.")...)
	watching := composer(c)

	if _, err := c.Inbound(context.Background(), "whatsapp",
		"book me the 9:40 to Boston"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if typed, want := watching.typed(), "typing:"+notify.TypingTellStreaming+" said"; typed != want {
		t.Fatalf("typing ran as %q, want %q", typed, want)
	}
}

func TestATellThatWasNotStreamedTypesWhenItArrives(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "You are errata-agent", Times: 1, Unannounced: true,
			Call: tellCall("Booked the 9:40 to Boston.")},
		model.MockRule{When: "You are errata-agent", Times: 1, Reply: ""})
	watching := composer(c)

	if _, err := c.Inbound(context.Background(), "whatsapp",
		"book me the 9:40 to Boston"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if typed, want := watching.typed(), "typing:"+notify.TypingTellReceived+" said"; typed != want {
		t.Fatalf("typing ran as %q, want %q", typed, want)
	}
}

func TestATellThatFailsStopsTheTyping(t *testing.T) {
	c := loop(t, telling("You are errata-agent", "Booked the 9:40 to Boston.")...)
	watching := composer(c)
	watching.refuse = true

	if _, err := c.Inbound(context.Background(), "whatsapp",
		"book me the 9:40 to Boston"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	want := "typing:" + notify.TypingTellStreaming + " stopped:" + notify.TypingNotSent
	if typed := watching.typed(); typed != want {
		t.Fatalf("typing ran as %q, want %q", typed, want)
	}
}

func TestAWorkerReportTypesOnlyWhenTheRunWritesToTheOwner(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "ended its run without writing", Times: 1, Reply: ""},
		model.MockRule{When: "SeatGeek is blocking", Times: 1,
			Call: tellCall("SeatGeek blocked the worker.")},
		model.MockRule{When: "SeatGeek is blocking", Times: 1, Reply: ""})
	watching := composer(c)

	c.workerSaid("", "step-1", "", false)
	c.Wait()
	if typed := watching.typed(); typed != "" {
		t.Fatalf("a quiet worker report typed: %q", typed)
	}

	c.workerSaid("", "step-2", "SeatGeek is blocking the page.", true)
	c.Wait()
	if typed, want := watching.typed(), "typing:"+notify.TypingTellStreaming+" said"; typed != want {
		t.Fatalf("typing ran as %q, want %q", typed, want)
	}
}

func TestAWorkerSeatNeverTypes(t *testing.T) {
	c := loop(t)
	watching := composer(c)

	run := &oneRun{core: c, worker: true}
	run.composing(context.Background(), true, notify.TypingTellStreaming)
	run.composing(context.Background(), false, notify.TypingNoTell)

	if typed := watching.typed(); typed != "" {
		t.Fatalf("a worker seat typed: %q", typed)
	}
}
