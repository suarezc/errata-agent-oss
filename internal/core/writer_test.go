package core

import (
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const writerMarker = "You are the writer of errata-agent"

const (
	theWrittenOnePager = "Accounts and what is shared\n" +
		"- The owner's Google calendar is shared with the agent's account (t1, 2026-09-05)"
)

// writesRecord is a writer pass that writes the occasion's document and onePager.
func writesRecord(onePager string) model.MockRule {
	return model.DeskWrites(map[string]string{"$DOC": "A day.", OnePagerFile: onePager})
}

func onWriter(t *testing.T, rules ...model.MockRule) *Core {
	t.Helper()
	return loop(t, append(rules, writesRecord(theWrittenOnePager))...)
}

func writerTurns(t *testing.T, c *Core) int {
	t.Helper()
	n := 0
	for _, path := range recordLogs(t, c) {
		turns, err := turnlog.Read(c.Store.DataDir(), path)
		if err != nil {
			continue
		}
		for _, turn := range turns {
			if turn.Kind == turnlog.KindModel && strings.Contains(turn.Prompt, model.DeskMarker) {
				n++
			}
		}
	}
	return n
}

func recordLogs(t *testing.T, c *Core) []string {
	t.Helper()
	out := []string{turnlog.ChannelPath(WriterLog)}
	tasks, err := c.Store.ListTasks()
	if err != nil {
		return out
	}
	for _, task := range tasks {
		out = append(out, turnlog.TaskPath(task.ID))
	}
	return out
}

func aTaskThatFound(t *testing.T, c *Core, goal, found string) store.Task {
	t.Helper()
	task, err := c.Store.CreateTask(goal, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Look", Brief: "look",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindReport,
		Title: "Report — " + goal, Body: found,
	}); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestEveryTurnIsShownTheOnePager(t *testing.T) {
	c := onWriter(t)
	if _, _, err := c.Store.WriteIndex(store.KindOnePager, theWrittenOnePager); err != nil {
		t.Fatal(err)
	}
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	text := LoopState(state)
	for _, want := range []string{
		"<" + prompts.OnePagerBlock,
		"The owner's Google calendar is shared with the agent's account",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the turn is not shown %q:\n%s", want, text)
		}
	}
}
