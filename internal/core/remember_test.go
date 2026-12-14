package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/turnlog"
)

func TestTheConversationIsShownThePreferenceFilesByIDAndNotTheirProse(t *testing.T) {
	c := loop(t)
	writtenDown(t, c, "Alex is 28 (said 2026-09-07).")
	writtenDown(t, c, "Alex always books an aisle seat.")
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"what notes do you have about me?"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	prompt := ""
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			prompt = turn.System + turn.Prompt
			break
		}
	}
	if prompt == "" {
		t.Fatal("the message set off no turn")
	}
	if !strings.Contains(prompt, "## "+prompts.HeadSubjects+"\n") ||
		!strings.Contains(prompt, "\n- "+seededFile+"\n") {
		t.Fatalf("the turn was not shown the subject index:\n%s", prompt)
	}
	for _, gone := range []string{seededProse, "aisle seat", "Alex is 28"} {
		if strings.Contains(prompt, gone) {
			t.Errorf("the turn carries %q from inside a file:\n%s", gone, prompt)
		}
	}
}

func TestNoTurnOfTheConversationCanWriteThePreferencesDocument(t *testing.T) {
	c := loop(t)
	writtenDown(t, c, "Alex is 28 (said 2026-09-07).")
	before := fileText(t, c, seededFile)
	for _, name := range []string{"remember", "forget"} {
		for _, def := range runner.AgentDefs() {
			if def.Name == name {
				t.Fatalf("the conversation is offered %q", name)
			}
		}
	}
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"forget my age and write down that I am 29"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	if got := fileText(t, c, seededFile); got != before {
		t.Fatalf("the file reads %q, want it as the writer left it", got)
	}
}
