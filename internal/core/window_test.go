package core

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const theOldest = "the first thing I asked you all day: the landlord wants the meter " +
	"reading before the end of the month and the number on the dial is 40917"

func wrote(n int) string {
	if n == 1 {
		return theOldest
	}
	return fmt.Sprintf("message %d — %s", n,
		strings.TrimSpace(strings.Repeat("and another thing. ", 30)))
}

func answered(n int) string {
	return fmt.Sprintf("reply %d — %s", n,
		strings.TrimSpace(strings.Repeat("here is what I found. ", 30)))
}

func aDayOfMessages(through int) []model.MockRule {
	rules := []model.MockRule{}
	for n := 1; n <= through; n++ {
		rules = append(rules, model.MockRule{
			When: wrote(n), Unless: wrote(n + 1), Times: 1, Reply: answered(n),
		})
	}
	return rules
}

func TestTheWindowSquashesAndTheMemoStandsWhereTheOldestExchangesWere(t *testing.T) {

	t.Setenv(runner.EnvWindowTokens, "4000")
	fake := browser.NewFake()
	c := loopWith(t, fake, append([]model.MockRule{composes(theMemo)},
		aDayOfMessages(16)...)...)

	for n := 1; n <= 16; n++ {
		if _, err := c.Inbound(context.Background(), "whatsapp", wrote(n)); err != nil {
			t.Fatal(err)
		}
		c.Wait()
	}

	turns := shownOf(t, c)
	if len(turns) != 16 {
		t.Fatalf("loop turns = %d, want one per message", len(turns))
	}
	last := turns[len(turns)-1]

	if n := strings.Count(last, "<now>"); n != 0 {
		t.Errorf("clocks in the window = %d, and nothing writes one", n)
	}
	memo := strings.Index(last, "Where this conversation stands")
	if memo < 0 {
		t.Fatalf("nothing was squashed out of a window a day of messages past "+
			"its budget:\n%s", head(last))
	}
	if n := strings.Count(last, "<state>\n"); n != 1 {
		t.Errorf("open lists in the prompt = %d, want the one the squash appends", n)
	}

	if !strings.Contains(last, theMemo) {
		t.Errorf("the head is not the memo the writer composed:\n%s", head(last))
	}
	if strings.Contains(last, messageBody(theOldest)) {
		t.Error("the oldest message is still in the thread the memo stands for")
	}

	order := -1
	for n := 1; n <= 16; n++ {
		at := messageAt(last, wrote(n))
		if at < 0 {
			continue
		}
		if at < order {
			t.Errorf("message %d is out of order in the window", n)
		}
		order = at
	}
	if messageAt(last, wrote(16)) < 0 {
		t.Error("the newest message is not in the window")
	}

	if strings.Contains(last, "checkpoint") {
		t.Error("a checkpoint call is in the window")
	}
	for _, turn := range turns {
		if strings.Contains(turn, `name="checkpoint"`) {
			t.Error("a checkpoint turn was taken")
		}
	}

	kept := c.win(c.loopChannel()).items
	before := withoutBooks(kept)
	if len(kept)-len(before) != 1 {
		t.Fatalf("open lists in the window the squash left = %d, want the one "+
			"the squash appends", len(kept)-len(before))
	}
	restarted := New(c.Store, c.Models, fake)
	t.Cleanup(restarted.Wait)
	after := restarted.win(restarted.loopChannel()).items
	if len(after) != len(before) {
		t.Fatalf("the window read back with %d items, want the %d written down "+
			"under the open list a restart drops", len(after), len(before))
	}
	for i := range after {
		if got, want := oneItem(after[i]), oneItem(before[i]); got != want {
			t.Errorf("item %d differs after a restart:\nwas  %s\nnow  %s", i, want, got)
		}
	}

	if _, err := restarted.Inbound(context.Background(), "whatsapp", wrote(17)); err != nil {
		t.Fatal(err)
	}
	restarted.Wait()
	turns = shownOf(t, restarted)
	last = turns[len(turns)-1]
	if strings.Contains(last, "<now>") {
		t.Errorf("the window after a restart carries a clock:\n%s", theEnd(last))
	}
	if n := strings.Count(last, "<state>\n"); n != 1 {
		t.Errorf("the window carries %d open lists on the first turn after a "+
			"restart, want the one put back when it is read", n)
	}
}

func oneItem(item model.Item) string {
	return prompts.Transcript([]model.Item{item})
}

func head(prompt string) string {
	if len(prompt) > 1500 {
		return prompt[:1500] + "\n…"
	}
	return prompt
}

func theEnd(prompt string) string {
	if len(prompt) > 1500 {
		return "…\n" + prompt[len(prompt)-1500:]
	}
	return prompt
}

func TestTheSquashPutsNoBooksBackAboveTheConversation(t *testing.T) {
	t.Setenv(runner.EnvWindowTokens, "4000")
	fake := browser.NewFake()
	c := loopWith(t, fake, append([]model.MockRule{composes(theMemo)},
		aDayOfMessages(16)...)...)

	for n := 1; n <= 16; n++ {
		if _, err := c.Inbound(context.Background(), "whatsapp", wrote(n)); err != nil {
			t.Fatal(err)
		}
		c.Wait()
	}

	heads := systemsOf(t, c)
	shown := shownOf(t, c)
	if len(heads) != len(shown) {
		t.Fatalf("heads = %d, turns = %d", len(heads), len(shown))
	}
	squashed := -1
	for i, turn := range shown {
		if squashed < 0 {
			if !strings.Contains(turn, "Where this conversation stands") {
				continue
			}
			squashed = i
		}
		for _, gone := range []string{"<state>\n", "<wakes>", "<standing>"} {
			if strings.Contains(heads[i], gone) {
				t.Fatalf("turn %d is the squash or past it and its head carries "+
					"%q:\n%s", i, gone, theEnd(heads[i]))
			}
		}
		for _, gone := range []string{"<wakes>", "<standing>"} {
			if strings.Contains(turn, gone) {
				t.Fatalf("turn %d is the squash or past it and carries %q, "+
					"and nothing writes one:\n%s", i, gone, theEnd(turn))
			}
		}
	}
	if squashed < 0 {
		t.Fatal("nothing was squashed out of a window a day of messages past its budget")
	}
}

func TestUnderStressWhatIsOutsideTheWindowsBudget(t *testing.T) {
	c := loop(t)
	system := prompts.AgentSystem()
	table := 0
	for _, def := range runner.AgentDefs() {
		table += len(def.Name) + len(def.Description) + len(def.Parameters)
	}
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"read the meter and tell me the number"); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	blocks := c.stateBlock()
	t.Logf("outside the budget: system prompt %d est_tokens, tool table %d, "+
		"head blocks %d — %d before a word of the thread",
		(len(system)+3)/4, (table+3)/4, (len(blocks)+3)/4,
		(len(system)+table+len(blocks)+3)/4)
}

func TestAWorkerIsShownNoTableOfTheWork(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Heard."},
		model.MockRule{When: "sign me in", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Sign in","brief":"sign in at rooms.example"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Signing in."},

		model.MockRule{When: "<brief>\nSign in", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"rooms.example sign in"}`)},
		model.MockRule{When: "<call_output>", Times: 1, Reply: "Signed in."},
	)
	c.Runner.Web = fixedIndex("the sign-in page is at /login")
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: pointer("Alex Rivera"), Timezone: pointer("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	span, err := c.Store.CreateTask("sign me in at rooms.example", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	shown := workerPrompts(t, c, worker.ID)
	if len(shown) != 2 {
		t.Fatalf("the worker took %d turns, want the two it was scripted for", len(shown))
	}
	for i, prompt := range shown {
		for _, never := range []string{"<state>\n", "<tasks>", "<task id=", "<step id=",
			"<waiting>", "<ledger>", "<recent>"} {
			if strings.Contains(prompt, never) {
				t.Errorf("the worker's turn %d carries %q:\n%s", i+1, never, prompt)
			}
		}

		if strings.Contains(prompt, "<now>") {
			t.Errorf("the worker's turn %d carries a clock:\n%s", i+1, prompt)
		}

		if !strings.Contains(prompt, "## "+prompts.HeadOwner) {
			t.Errorf("the worker's turn %d does not say who the owner is:\n%s", i+1, prompt)
		}
	}
}

func TestTheLoopsOwnRunIsNoRowInItsOwnTable(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Heard."},
		model.MockRule{When: "sign me in", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Sign in","brief":"sign in at rooms.example"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Signing in."},
		model.MockRule{When: "<brief>\nSign in", Times: 1, Reply: "Signed in."},
	)
	span, err := c.Store.CreateTask("sign me in at rooms.example", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	root, found, err := c.rootStep(span.ID)
	if err != nil || !found {
		t.Fatalf("the span opened no step of its own: %v", err)
	}

	if root.Kind != store.KindLoop {
		t.Errorf("the span's own step is a %q", root.Kind)
	}
	for i, turn := range wordsOf(t, c) {
		if strings.Contains(turn, root.ID) {
			t.Errorf("turn %d is shown the run it is taking, as %s:\n%s",
				i, root.ID, theEnd(turn))
		}
	}

	last := lastPrompt(t, c)
	if strings.Contains(last, `<item id="`+span.ID+`"`) {
		t.Errorf("the span the loop is running in is a row of its own list:\n%s",
			theEnd(last))
	}
	if whole := wholeOf(t, tools.ReadRecord(c.Store, span.ID, c.stepProgress)); !strings.Contains(
		whole, `<step id="`+worker.ID+`" kind="worker"`) {
		t.Errorf("the task read back does not carry the worker it hired:\n%s", whole)
	}
}

func workerPrompts(t *testing.T, c *Core, workerID string) []string {
	t.Helper()
	step, err := c.Store.GetStep(workerID)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := turnlog.Read(c.Store.DataDir(), step.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			out = append(out, turn.Prompt)
		}
	}
	return out
}
