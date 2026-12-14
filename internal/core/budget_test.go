package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func workerFinishes() model.MockRule {
	return model.MockRule{When: "You are errata-agent", Reply: "Read it."}
}

func TestARunOverItsTokenCeilingIsNotStopped(t *testing.T) {
	c := loop(t, model.MockRule{
		When: "You are errata-agent", Times: 1,
		Call: model.Calls("search_record", `{"query":"the report","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}, workerFinishes())

	task, err := c.Store.CreateTask("read the report", store.Constraints{TokenCap: 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Fatalf("steps = %d — a run is one step of its span", len(steps))
	}

	if steps[0].Status != store.StepDone {
		t.Fatalf("step = %s: %s — the ceiling failed the run it was told to",
			steps[0].Status, steps[0].Summary)
	}

	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		if strings.Contains(turn.Prompt, "ceiling=") || strings.Contains(turn.Prompt, "<meter") {
			t.Errorf("turn %d was taken with the meter in front of it:\n%s", turn.N, turn.Prompt)
		}
	}

	if spent := runner.TokensSpent(c.Store, task.ID); spent < 20 {
		t.Errorf("tokens spent = %d, and one turn alone is more than that", spent)
	}
	if _, over := runner.OverTokenCap(c.Store, task); !over {
		t.Error("the record does not say the task is over its ceiling")
	}
}

func TestATaskWithNoCeilingIsNeverOverIt(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the report", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, over := runner.OverTokenCap(c.Store, task); over {
		t.Error("a task with no token cap was reported over it")
	}
}

func taskWithALandedStep(t *testing.T, c *Core) (store.Task, store.Step) {
	t.Helper()
	task, err := c.Store.CreateTask("get the order ready", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Fill the order in",
		Brief: "fill it in", Consequential: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ClaimStep(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(step.ID, store.StepDone, "Filled in.", ""); err != nil {
		t.Fatal(err)
	}
	return task, step
}

func mustArtifacts(t *testing.T, c *Core, taskID string) []store.Artifact {
	t.Helper()
	artifacts, err := c.Store.ListArtifacts(taskID)
	if err != nil {
		t.Fatal(err)
	}
	return artifacts
}

func eventPayload(t *testing.T, c *Core, taskID, eventType string) string {
	t.Helper()
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == eventType {
			return string(e.Payload)
		}
	}
	t.Fatalf("no %s event on task %s", eventType, taskID)
	return ""
}
