package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/turnlog"
)

const (
	askedFirst  = "did you send the note to the landlord?"
	saidFirst   = "No — I have not sent it."
	askedSecond = "why did you say you had not?"
	saidSecond  = "Because I had not: nothing left here for the landlord."
	askedThird  = "and are you sure about that?"
)

func wordsOf(t *testing.T, c *Core) []string {
	t.Helper()
	return promptsOf(t, c, false)
}

func shownOf(t *testing.T, c *Core) []string {
	t.Helper()
	return promptsOf(t, c, true)
}

func promptsOf(t *testing.T, c *Core, fold bool) []string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind != turnlog.KindModel || turn.Seat != turnlog.SeatAgent {
			continue
		}
		if fold {
			out = append(out, turn.System+"\n"+turn.Prompt)
			continue
		}
		out = append(out, turn.Prompt)
	}
	return out
}

func messageBody(text string) string { return "\n" + text + "\n</message>" }

func messageAt(prompt, text string) int {
	return strings.Index(prompt, messageBody(text))
}

func between(t *testing.T, prompt string) bool {
	t.Helper()
	said := strings.Index(prompt, "<assistant>\n"+saidFirst+"\n</assistant>")
	first, second := messageAt(prompt, askedFirst), messageAt(prompt, askedSecond)
	if said < 0 || first < 0 || second < 0 {
		return false
	}
	return first < said && said < second
}

func TestWhatTheLoopSaidIsInFrontOfItWhenTheOwnerAsksAboutIt(t *testing.T) {
	fake := browser.NewFake()
	c := loopWith(t, fake,
		model.MockRule{When: askedFirst, Unless: askedSecond, Times: 1, Reply: saidFirst},
		model.MockRule{When: askedSecond, Unless: askedThird, Times: 1, Reply: saidSecond},
		model.MockRule{When: askedThird, Times: 1, Reply: "Yes."},
	)

	if _, err := c.Inbound(context.Background(), "whatsapp", askedFirst); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if _, err := c.Inbound(context.Background(), "whatsapp", askedSecond); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	prompts := wordsOf(t, c)
	if len(prompts) != 2 {
		t.Fatalf("loop turns = %d, want the two the owner's two messages took", len(prompts))
	}
	if !between(t, prompts[1]) {
		t.Fatalf("the turn asked about the reply could not see it:\n%s", prompts[1])
	}

	restarted := New(c.Store, c.Models, fake)
	t.Cleanup(restarted.Wait)
	if _, err := restarted.Inbound(context.Background(), "whatsapp", askedThird); err != nil {
		t.Fatal(err)
	}
	restarted.Wait()

	prompts = wordsOf(t, restarted)
	if len(prompts) != 3 {
		t.Fatalf("loop turns = %d after the restart, want three", len(prompts))
	}
	if !between(t, prompts[2]) {
		t.Fatalf("a window rebuilt off the log lost what the agent said:\n%s", prompts[2])
	}
	if !strings.Contains(prompts[2], "<assistant>\n"+saidSecond+"\n</assistant>") {
		t.Errorf("the second reply is not in the rebuilt window either:\n%s", prompts[2])
	}
}
