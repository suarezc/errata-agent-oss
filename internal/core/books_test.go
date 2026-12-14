package core

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

const aLongOutcome = "Tell the owner the moment the export controls on the " +
	"réfrigérant they asked about are published — the whole notice, not the headline"

func twoEntries(t *testing.T, c *Core) (owner, loop store.Entry) {
	t.Helper()
	loop, err := c.Store.OpenEntry(store.EntryInput{
		Title: aLongOutcome, Carrier: "the loop"})
	if err != nil {
		t.Fatal(err)
	}
	owner, err = c.Store.OpenEntry(store.EntryInput{
		Title: "Send the landlord the meter reading", Carrier: "the owner"})
	if err != nil {
		t.Fatal(err)
	}
	return owner, loop
}

func squashedAt(t *testing.T, turns []string) int {
	t.Helper()
	for i, turn := range turns {
		if strings.Contains(turn, "Where this conversation stands") {
			return i
		}
	}
	t.Fatal("nothing was squashed out of a window a day of messages past its budget")
	return -1
}

func TestTheOpenLedgerComesBackAtTheSeamAsTheLastItem(t *testing.T) {
	c := squashing(t, 16, composes(theMemo))
	owner, loop := twoEntries(t, c)
	aDayPast(t, c, 16)

	turns := wordsOf(t, c)
	at := squashedAt(t, turns)
	seam := turns[at]

	want := strings.TrimSpace(LedgerBlock(openEntries(t, c), nil))
	found := strings.Index(seam, want)
	if found < 0 {
		t.Fatalf("the turn the squash ran on does not carry the open list "+
			"ledger_list reads:\nwant\n%s\ngot\n%s", want, theEnd(seam))
	}
	if rest := strings.TrimSpace(seam[found+len(want):]); rest != "</user>" {
		t.Errorf("the open list is not the last item of the window; after it:\n%s", rest)
	}

	if first, second := strings.Index(want, owner.ID), strings.Index(want, loop.ID); first > second {
		t.Errorf("the entry the owner carries is not first:\n%s", want)
	}

	line := ""
	for _, row := range strings.Split(want, "\n") {
		if strings.Contains(row, `id="`+loop.ID+`"`) {
			line = row
		}
	}
	if line == "" {
		t.Fatalf("the open list has no row for %s:\n%s", loop.ID, want)
	}
	title := strings.TrimSuffix(line[strings.Index(line, ">")+1:], "</item>")
	if n := len([]rune(title)); n != tools.RowChars+1 {
		t.Errorf("the clipped outcome is %d runes, want %d and an ellipsis",
			n, tools.RowChars)
	}
	if strings.Contains(seam, "<wakes>") || strings.Contains(seam, "<standing>") {
		t.Errorf("the seam carries books that are not the ledger:\n%s", theEnd(seam))
	}
}

func TestASecondSquashLeavesOneOpenListInTheWindow(t *testing.T) {
	c := squashing(t, 32, composes(theMemo))
	twoEntries(t, c)
	aDayPast(t, c, 32)

	landed, err := c.Store.EventsOfType(runner.EventWindowSquashed, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(landed) < 2 {
		t.Fatalf("squashes landed = %d, want the two a day of messages twice "+
			"over the budget takes", len(landed))
	}
	items := c.win(c.loopChannel()).items
	if n := len(items) - len(withoutBooks(items)); n != 1 {
		t.Fatalf("open lists in the window after %d squashes = %d, want one",
			len(landed), n)
	}
	if n := strings.Count(lastPrompt(t, c), "<state>\n"); n != 1 {
		t.Errorf("open lists in the last prompt = %d, want one", n)
	}
}

func TestTheSeamDropsTheOpenListItWroteLastTime(t *testing.T) {
	c := loop(t)
	owner, _ := twoEntries(t, c)

	stale := model.UserItem("<state>\n<item id=\"entry-gone\" status=\"pending\">" +
		"what the ledger said two squashes ago</item>\n</state>")
	message := model.UserItem("<message>\nthe meter reads 40917\n</message>")
	r := &oneRun{core: c, conv: &runner.Conversation{
		Items: []model.Item{stale, message}}}
	r.books()

	items := r.conv.Items
	if len(items) != 2 {
		t.Fatalf("items after the seam = %d, want the message and one open list", len(items))
	}
	if items[0].Text != message.Text {
		t.Errorf("the seam did not leave the conversation alone:\n%s", items[0].Text)
	}
	if !runner.IsStateBlock(items[1]) {
		t.Fatalf("the last item is not an open list:\n%s", items[1].Text)
	}
	if strings.Contains(items[1].Text, "entry-gone") {
		t.Errorf("the open list the seam wrote last time is still here:\n%s", items[1].Text)
	}
	if !strings.Contains(items[1].Text, owner.ID) {
		t.Errorf("the open list does not carry the entry the owner carries:\n%s",
			items[1].Text)
	}

	r.books()
	if len(r.conv.Items) != 2 {
		t.Fatalf("items after a second seam = %d, want the message and one open list",
			len(r.conv.Items))
	}
}

func TestAWindowThatNeverSquashedCarriesNoOpenList(t *testing.T) {
	c := loopWith(t, browser.NewFake(),
		model.MockRule{When: "the meter reads 40917", Reply: "Noted."})
	twoEntries(t, c)
	says(t, c, "the meter reads 40917")

	landed, err := c.Store.EventsOfType(runner.EventWindowSquashed, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(landed) != 0 {
		t.Fatalf("squashes landed = %d on a window inside its budget", len(landed))
	}
	for i, turn := range shownOf(t, c) {
		if strings.Contains(turn, "<state>\n") {
			t.Errorf("turn %d of a record that has never squashed carries an "+
				"open list:\n%s", i, theEnd(turn))
		}
	}
	for _, item := range c.win(c.loopChannel()).items {
		if runner.IsStateBlock(item) {
			t.Errorf("the window carries %q before anything squashed", item.Text)
		}
	}
}
