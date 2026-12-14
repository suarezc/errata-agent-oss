package core

import (
	"testing"
	"time"

	"errata-agent/internal/store"
)

func TestAStepTheLastProcessLeftClaimedIsLandedByTheNextOne(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "Book the room",
		Brief: "book it", Meta: map[string]any{"spawned": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(step.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}

	next := New(c.Store, c.Models, nil)
	t.Cleanup(next.Wait)
	next.Strand()

	landed, err := next.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if landed.Status != store.StepFailed {
		t.Errorf("the step is %s — a claim nobody holds is work nobody is doing",
			landed.Status)
	}
	if landed.Summary == "" {
		t.Error("it landed with no reason, so the loop has nothing to say about it")
	}
	if !hasEvent(t, next, span.ID, EventWorkerStranded) {
		t.Error("nothing on the record says the step was stranded")
	}
}

func TestStrandLeavesAStepWithNothingClaimedAlone(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "Book the room", Brief: "book it",
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Strand()
	after, err := c.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != store.StepPending {
		t.Errorf("an unclaimed step is %s after a strand, want pending", after.Status)
	}
}

func TestStrandRetiresAParkTheLastProcessHeld(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("get a car", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "Price the ride", Brief: "price it",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(step.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if parked, err := c.Store.ParkStep(step.ID, "$18.40", time.Now()); err != nil || !parked {
		t.Fatalf("park = %v, %v", parked, err)
	}

	next := New(c.Store, c.Models, nil)
	t.Cleanup(next.Wait)
	next.Strand()

	after, err := next.Store.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status == store.StepParked {
		t.Error("the park stands after a restart, and no steer can reach it")
	}
	if !hasEvent(t, next, span.ID, EventStepRetired) {
		t.Error("nothing on the record says the park was retired")
	}
}
