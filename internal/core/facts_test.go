package core

import (
	"testing"

	"errata-agent/internal/store"
)

func TestAStoredStepCarriesNoBrowserProfile(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Sign in",
		Meta: map[string]any{"profile": "hostelworld.com"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, stored := range []store.StepInput{
		{TaskID: task.ID, Kind: store.KindWorker, Title: "Book it",
			Brief: "Fill the booking in and stop at the button."},
		{TaskID: task.ID, Kind: store.KindWorker, Title: "Check it",
			Brief: "Read the confirmation back."},
	} {
		if _, err := c.Store.AddStep(stored); err != nil {
			t.Fatal(err)
		}
	}
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("steps = %d, want the one already there and the two stored", len(steps))
	}
	for _, step := range steps[1:] {
		for _, key := range []string{"profile", "profileInherited"} {
			if _, found := step.Meta[key]; found {
				t.Errorf("step %s (%s) carries %s = %v", step.ID, step.Title,
					key, step.Meta[key])
			}
		}
	}
}
