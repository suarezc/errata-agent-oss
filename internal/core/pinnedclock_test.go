package core

import (
	"context"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

func TestNothingComesDueOnAClockThatDoesNotMove(t *testing.T) {
	const ask = "text me at 6pm saying the roast goes in"

	noon, err := time.Parse(time.RFC3339, "2026-09-08T12:00:00-04:00")
	if err != nil {
		t.Fatal(err)
	}
	c := loop(t,
		model.MockRule{
			When: "You are errata-agent", Unless: `"status":"set"`, Times: 1,
			Call: model.Calls(schema.WakeTool, `{"kind":"exact",
			  "at":"2026-09-08T18:00:00-04:00","every":null,"threshold":0,
			  "prompt":"say the roast goes in","trigger":null,"task":null}`),
		},
		model.MockRule{
			When:  `"status":"set"`,
			Reply: "Set for six.",
		},
	)
	c.Now, c.Runner.Now = func() time.Time { return noon }, func() time.Time { return noon }

	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if inbound.TaskID() == "" {
		t.Fatalf("the ask opened no work: %v", inbound.Kinds())
	}

	standing, err := c.Store.StandingWakes()
	if err != nil {
		t.Fatal(err)
	}
	if len(standing) != 1 {
		t.Fatalf("the run put %d wakes on the clock: %+v", len(standing), standing)
	}
	set := standing[0]
	if set.LastFired != "" {
		t.Fatalf("the wake fired before any clock ran at all: %+v", set)
	}

	ctx, stop := context.WithCancel(context.Background())
	go c.TickEvery(ctx, time.Millisecond)
	deadline := time.Now().Add(150 * time.Millisecond)
	for time.Now().Before(deadline) {
		read, err := c.Store.GetWake(set.ID)
		if err != nil {
			t.Fatal(err)
		}
		if read.LastFired != "" || !read.Standing() {
			stop()
			c.Wait()
			t.Fatalf("the wake fired on a clock that does not reach its moment: %+v", read)
		}
	}
	stop()
	c.Wait()
}
