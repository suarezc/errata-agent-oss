package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/turnlog"
)

const theMemo = "The owner and this agent are mid-way through the meter reading. " +
	"Open: the landlord is still waiting on the reading, and t41 is open for it. " +
	"Already answered: the dial reads 40917, and they have been told so. " +
	"Unanswered: they asked whether the reading is due before or after the 30th."

const quiet = "thanks, that is all for now"

func composes(memo string) model.MockRule {
	return model.MockRule{When: "<composing>", Call: model.Calls("compose",
		`{"memo":`+quoted(memo)+`,"unexpressed":null}`)}
}

func squashing(t *testing.T, through int, writer ...model.MockRule) *Core {
	t.Helper()

	t.Setenv(runner.EnvWindowTokens, "2000")
	rules := append([]model.MockRule{}, writer...)
	rules = append(rules, aDayOfMessages(through)...)
	rules = append(rules, model.MockRule{When: quiet, Reply: "noted."})
	return loopWith(t, browser.NewFake(), rules...)
}

func says(t *testing.T, c *Core, text string) {
	t.Helper()
	saysOnly(t, c, text)
	c.Wait()
}

func saysOnly(t *testing.T, c *Core, text string) {
	t.Helper()
	if _, err := c.Inbound(context.Background(), "whatsapp", text); err != nil {
		t.Fatal(err)
	}
}

func aDayPast(t *testing.T, c *Core, through int) {
	t.Helper()
	for n := 1; n <= through; n++ {
		says(t, c, wrote(n))
	}
}

func lastPrompt(t *testing.T, c *Core) string {
	t.Helper()
	return newest(t, wordsOf(t, c))
}

func lastShown(t *testing.T, c *Core) string {
	t.Helper()
	return newest(t, shownOf(t, c))
}

func newest(t *testing.T, turns []string) string {
	t.Helper()
	if len(turns) == 0 {
		t.Fatal("the conversation took no turn")
	}
	return turns[len(turns)-1]
}

func composing(t *testing.T, c *Core) []string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(WriterLog))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel && strings.Contains(turn.Prompt, "<composing>") {
			out = append(out, turn.Prompt)
		}
	}
	return out
}

func TestTheMemoTakesTheHeadTheTurnAfterItIsComposed(t *testing.T) {
	c := squashing(t, 16, composes(theMemo))
	aDayPast(t, c, 16)
	says(t, c, quiet)

	last := lastPrompt(t, c)
	if !strings.Contains(last, theMemo) {
		t.Fatalf("the memo is not at the head of the window:\n%s", head(last))
	}
	if !strings.Contains(last, "Where this conversation stands") {
		t.Errorf("the head does not say what it is:\n%s", head(last))
	}

	if n := strings.Count(last, theMemo); n != 1 {
		t.Errorf("the memo is in the window %d times", n)
	}

	if messageAt(last, wrote(1)) >= 0 {
		t.Error("the oldest message is still in the thread")
	}
	if written, err := c.Store.EventsOfType(EventMemoComposed, 10); err != nil ||
		len(written) == 0 {
		t.Fatalf("composed events = %d (%v)", len(written), err)
	}
}

func TestTheMemoCarriesTheSeamsOpenLoopAnswerAndQuestion(t *testing.T) {
	c := squashing(t, 16, composes(theMemo))
	aDayPast(t, c, 16)
	says(t, c, quiet)

	shown := composing(t, c)
	if len(shown) == 0 {
		t.Fatal("the writer was never asked for a memo")
	}

	if !strings.Contains(shown[0], theOldest) {
		t.Errorf("the pass was not shown what the owner actually said:\n%s", head(shown[0]))
	}
	for _, want := range []string{"<composing>", "<stretch", "Write it in `memo`."} {
		if !strings.Contains(shown[0], want) {
			t.Errorf("the pass was not shown %q:\n%s", want, head(shown[0]))
		}
	}

	last := lastPrompt(t, c)
	for _, want := range []string{
		"the landlord is still waiting on the reading, and t41 is open for it",
		"the dial reads 40917, and they have been told so",
		"they asked whether the reading is due before or after the 30th",
	} {
		if !strings.Contains(last, want) {
			t.Errorf("the head does not carry %q:\n%s", want, head(last))
		}
	}
}

func TestAWriterThatRefusesLeavesTheConversationWhole(t *testing.T) {
	c := squashing(t, 16, model.MockRule{
		When: "<composing>", Reply: "Here is a memo, in prose, which is not a call.",
	})
	aDayPast(t, c, 16)
	says(t, c, quiet)

	last := lastPrompt(t, c)
	if strings.Contains(last, "Where this conversation stands") {
		t.Fatalf("a memo went on the window after the writer refused:\n%s", head(last))
	}
	if !strings.Contains(last, theOldest) {
		t.Errorf("the conversation lost the owner's first message:\n%s", head(last))
	}
	failed, err := c.Store.EventsOfType(EventMemoFailed, 10)
	if err != nil || len(failed) == 0 {
		t.Fatalf("failed events = %d (%v)", len(failed), err)
	}

	started, err := c.Store.EventsOfType(runner.EventWindowFreezing, 10)
	if err != nil || len(started) < 2 {
		t.Errorf("squashes started = %d (%v), want more than one", len(started), err)
	}
}

func TestOnlyOneSquashRunsAtATime(t *testing.T) {
	gate := make(chan struct{})
	c := squashing(t, 16,
		model.MockRule{When: "<composing>", Times: 1, Hold: gate,
			Call: model.Calls("compose", `{"memo":`+quoted(theMemo)+`,"unexpressed":null}`)},
		composes(theMemo))

	for n := 1; n <= 16; n++ {
		saysOnly(t, c, wrote(n))
	}
	started, err := c.Store.EventsOfType(runner.EventWindowFreezing, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 {
		t.Errorf("squashes started while the writer was held = %d, want one", len(started))
	}
	close(gate)
	c.Wait()
	says(t, c, quiet)

	last := lastPrompt(t, c)
	if !strings.Contains(last, theMemo) {
		t.Errorf("the memo is not at the head:\n%s", head(last))
	}
	landed, err := c.Store.EventsOfType(runner.EventWindowSquashed, 10)
	if err != nil || len(landed) == 0 {
		t.Fatalf("squashes landed = %d (%v)", len(landed), err)
	}
}

func TestMessagesThatArriveDuringCompositionStayInTheLiveThread(t *testing.T) {
	gate := make(chan struct{})
	c := squashing(t, 12, model.MockRule{When: "<composing>", Hold: gate,
		Call: model.Calls("compose", `{"memo":`+quoted(theMemo)+`,"unexpressed":null}`)})

	for n := 1; n <= 12; n++ {
		saysOnly(t, c, wrote(n))
	}

	saysOnly(t, c, quiet)
	close(gate)
	c.Wait()
	says(t, c, quiet)

	last := lastPrompt(t, c)
	if !strings.Contains(last, theMemo) {
		t.Fatalf("the memo did not land:\n%s", head(last))
	}
	if messageAt(last, quiet) < 0 {
		t.Error("a message that arrived while the writer was writing is not in the thread")
	}
	if n := strings.Count(last, messageBody(quiet)); n != 2 {
		t.Errorf("the live thread holds %d of the small messages, want both", n)
	}
}

func TestARestartReadsTheWindowBackWhole(t *testing.T) {
	fake := browser.NewFake()
	t.Setenv(runner.EnvWindowTokens, "2000")
	rules := append([]model.MockRule{composes(theMemo)}, aDayOfMessages(9)...)
	rules = append(rules, model.MockRule{When: quiet, Reply: "noted."})
	c := loopWith(t, fake, rules...)
	aDayPast(t, c, 8)
	says(t, c, quiet)
	before := lastPrompt(t, c)

	restarted := New(c.Store, c.Models, fake)
	t.Cleanup(restarted.Wait)
	says(t, restarted, quiet)

	last := lastPrompt(t, restarted)
	if !strings.Contains(before, theMemo) {
		t.Fatalf("the memo never landed before the restart:\n%s", head(before))
	}
	if !strings.Contains(last, theMemo) {
		t.Fatalf("the window read back without the memo:\n%s", head(last))
	}
	if !strings.Contains(last, messageBody(quiet)) {
		t.Error("the window read back without the message before the restart")
	}
}

func TestARestartWithNoStoredWindowStartsEmpty(t *testing.T) {
	c := loopWith(t, browser.NewFake())
	t.Cleanup(c.Wait)
	w := c.win("channel/nothing-here.jsonl")
	if len(w.items) != 0 {
		t.Errorf("a conversation with no stored window read back %d items", len(w.items))
	}
	if memo, generation := w.slide.Memo(); memo != "" || generation != 0 {
		t.Errorf("it read back a memo %q at generation %d", memo, generation)
	}
}

func once(rule model.MockRule) model.MockRule {
	rule.Times = 1
	return rule
}

func TestTheDocumentIsTendedByTheDayAndNotByTheSquash(t *testing.T) {
	needsDesk(t)
	const parking = "Make sure there is parking please"
	c := squashing(t, 16, composes(theMemo))
	writtenDown(t, c, "Prefer parking if possible.")

	spoke(t, c, parking)
	c.appendItem(c.loopChannel(), prompts.LoopMessage(parking, "", "", c.ownerZone(), c.now()), parking)
	rewritten := "Stated explicitly by [[user]]: **book somewhere with parking.**"
	c.Models.MockRules = append([]model.MockRule{writesFiles(subject(seededFile, rewritten))},
		c.Models.MockRules...)

	aDayPast(t, c, 16)

	if tended, err := c.Store.EventsOfType(EventPreferencesTended, 10); err != nil ||
		len(tended) != 0 {
		t.Fatalf("the squash tended the document %d times (%v)", len(tended), err)
	}

	if err := dayPass(c); err != nil {
		t.Fatal(err)
	}

	if got := fileText(t, c, seededFile); got != rewritten {
		t.Errorf("the file reads %q, want what the day wrote", got)
	}
	tended, err := c.Store.EventsOfType(EventPreferencesTended, 10)
	if err != nil || len(tended) == 0 {
		t.Fatalf("tended events = %d (%v)", len(tended), err)
	}
}
