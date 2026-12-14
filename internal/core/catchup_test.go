package core

import (
	"context"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func catchingUp(t *testing.T, at time.Time, rules ...model.MockRule) (*Core, *clock) {
	t.Helper()
	c, hands, _ := timed(t, at, append(rules, rollsUp("A day.", "Open"))...)
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: ptr("Alex Rivera"), Timezone: ptr("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	return c, hands
}

func failedFor(t *testing.T, c *Core, date string) int {
	t.Helper()
	n := 0
	for _, payload := range events(t, c, EventConsolidateFailed) {
		if payload["for"] == date {
			n++
		}
	}
	return n
}

func TestATickReturnsAndFiresAWakeWhileTheCatchUpWaitsOnTheModel(t *testing.T) {
	base := time.Date(2026, 9, 19, 16, 0, 0, 0, time.UTC)
	gate := make(chan struct{})
	held := rollsUp("A day.", "Open")
	held.Hold, held.Times = gate, 1
	c, hands := catchingUp(t, base, held)
	yesterday := daysBack(t, c, base, 1)
	saidOn(t, c, yesterday, "a note from yesterday")

	if !c.CatchUp(context.Background(), hands.now()) {
		t.Fatal("the start trigger did not begin a walk")
	}
	waitForPasses(t, c, 1)

	if _, err := c.Store.AddWake(store.WakeInput{
		Kind: store.WakeExact, At: base.Add(-time.Minute), Prompt: "Ping the owner.",
	}); err != nil {
		t.Fatal(err)
	}
	ticked := make(chan struct{})
	go func() {
		c.Tick(context.Background(), hands.now())
		close(ticked)
	}()
	select {
	case <-ticked:
	case <-time.After(10 * time.Second):
		t.Fatal("the tick waited on the walk's model call")
	}
	if fired := events(t, c, EventWakeFired); len(fired) != 1 {
		t.Errorf("%d wakes fired while the walk was held, want 1", len(fired))
	}
	if days := rolledFor(t, c, store.KindDay); len(days) != 0 {
		t.Errorf("the held day is already rolled up: %v", days)
	}

	close(gate)
	c.Wait()
	if days := rolledFor(t, c, store.KindDay); timesIn(days, yesterday) != 1 {
		t.Errorf("after the release the days rolled up are %v, want %s once", days, yesterday)
	}
}

func TestAFailedDayWaitsForTheNextOwnerDay(t *testing.T) {
	base := time.Date(2026, 9, 19, 16, 0, 0, 0, time.UTC)
	c, hands := catchingUp(t, base)
	yesterday := daysBack(t, c, base, 1)
	c.Models.MockRules = append([]model.MockRule{failsFor(yesterday)}, c.Models.MockRules...)
	saidOn(t, c, yesterday, "a note from yesterday")

	c.Tick(context.Background(), hands.now())
	c.Wait()
	if failedFor(t, c, yesterday) != 1 || len(rolledFor(t, c, store.KindDay)) != 0 {
		t.Fatalf("after the first tick: failed %d, rolled %v",
			failedFor(t, c, yesterday), rolledFor(t, c, store.KindDay))
	}
	passes := rollupPasses(t, c)

	for _, later := range []time.Duration{15 * time.Second, time.Hour, 6 * time.Hour} {
		hands.set(base.Add(later))
		c.Tick(context.Background(), hands.now())
		c.Wait()
	}
	if again := rollupPasses(t, c); again != passes {
		t.Errorf("later ticks of the same owner day made %d more passes, want none",
			again-passes)
	}
	if failedFor(t, c, yesterday) != 1 {
		t.Errorf("the failed day was recorded %d times, want once", failedFor(t, c, yesterday))
	}

	hands.set(base.Add(24 * time.Hour))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if days := rolledFor(t, c, store.KindDay); timesIn(days, yesterday) != 1 {
		t.Errorf("after the day changed the days rolled up are %v, want %s once", days, yesterday)
	}
}

func TestOneWalkRunsAtATimeAndATransportErrorIsRecordedOnce(t *testing.T) {
	base := time.Date(2026, 9, 19, 16, 0, 0, 0, time.UTC)
	gate := make(chan struct{})
	held := rollsUp("A day.", "Open")
	held.Hold, held.Times = gate, 1
	c, hands := catchingUp(t, base, held)
	yesterday := daysBack(t, c, base, 1)
	saidOn(t, c, yesterday, "a note from yesterday")

	ctx, cancel := context.WithCancel(context.Background())
	if !c.CatchUp(ctx, hands.now()) {
		t.Fatal("the start trigger did not begin a walk")
	}
	waitForPasses(t, c, 1)
	if c.CatchUp(context.Background(), hands.now()) {
		t.Error("a second trigger began a walk while one was in flight")
	}
	hands.set(base.Add(24 * time.Hour))
	c.Tick(context.Background(), hands.now())
	if c.CatchUp(context.Background(), hands.now()) {
		t.Error("a trigger after a new-day tick began a walk while one was in flight")
	}

	cancel()
	c.Wait()
	if passes := rollupPasses(t, c); passes != 1 {
		t.Errorf("%d rollup passes ran, want the one walk's single pass", passes)
	}
	if failedFor(t, c, yesterday) != 1 {
		t.Errorf("the transport error was recorded %d times, want once",
			failedFor(t, c, yesterday))
	}
}

func waitForPasses(t *testing.T, c *Core, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for rollupPasses(t, c) < want {
		if time.Now().After(deadline) {
			t.Fatalf("the walk never reached the model: %d passes", rollupPasses(t, c))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
