package core

import (
	"context"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/turnlog"
)

func TestTheWriterThinksLessHardThanTheWork(t *testing.T) {
	const ask = "what does the RFC say MUST means?"
	c := loop(t,
		model.MockRule{
			When:  "You are errata-agent",
			Reply: "It means an absolute requirement.",
		},
		rollsUp("The RFC was read.", ""),
	)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()
	if taskID == "" {
		t.Fatalf("the message opened no work: %v", inbound.Kinds())
	}

	effortsIn := func(path string) []string {
		t.Helper()
		turns, err := turnlog.Read(c.Store.DataDir(), path)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, turn := range turns {
			if turn.Kind != turnlog.KindModel {
				continue
			}
			effort, _ := turn.Params["effort"].(string)
			out = append(out, effort)
		}
		return out
	}

	for _, effort := range effortsIn(turnlog.StepPath(taskID, oneStepOf(t, c, taskID))) {
		if effort != model.DefaultEffort {
			t.Errorf("a turn on the step ran at %q, want the worker's own", effort)
		}
	}

	if onTask := effortsIn(turnlog.TaskPath(taskID)); len(onTask) != 0 {
		t.Errorf("a task that landed wrote %d writer turns to its own log (%v)", len(onTask), onTask)
	}

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}
	day := effortsIn(turnlog.ChannelPath(WriterLog))
	if len(day) != 1 || day[0] != model.DefaultWriterEffort {
		t.Errorf("the day pass ran at %v, want one turn at the writer's own %q",
			day, model.DefaultWriterEffort)
	}
}

func oneStepOf(t *testing.T, c *Core, taskID string) string {
	t.Helper()
	steps, err := c.Store.ListSteps(taskID)
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
	return steps[0].ID
}
