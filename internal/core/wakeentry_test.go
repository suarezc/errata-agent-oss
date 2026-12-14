package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func stateOf(t *testing.T, c *Core) string {
	t.Helper()
	rows, loose, err := tools.Books(c.Store)
	if err != nil {
		t.Fatal(err)
	}
	return LedgerBlock(rows, loose)
}

func TestAWakeSetForAnEntryIsListedUnderItInTheState(t *testing.T) {
	base := time.Date(2026, 10, 15, 3, 44, 0, 0, time.UTC)
	c, _, _ := timed(t, base)
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title:   "Remind the owner before JetBlue H-EXAMPL's free cancellation ends",
		Carrier: store.HolderYou})
	if err != nil {
		t.Fatal(err)
	}
	set := c.setWake(schema.WakeArgs{Kind: "exact",
		At:     base.Add(23 * time.Hour).Format(time.RFC3339),
		Prompt: "Remind the owner to decide on JetBlue H-EXAMPL.", Entry: entry.ID})
	if set.Status != WakeSet {
		t.Fatalf("wake answered %+v", set)
	}
	if wake, err := c.Store.GetWake(set.Wake); err != nil || wake.EntryID != entry.ID {
		t.Fatalf("the wake reads back as %+v (%v), want entry %s", wake, err, entry.ID)
	}

	state := stateOf(t, c)
	item := state[strings.Index(state, `<item id="`+entry.ID+`"`):]
	item = item[:strings.Index(item, "</item>")]
	if !strings.Contains(item, "wake "+set.Wake+", next ") ||
		!strings.Contains(item, "Remind the owner to decide on JetBlue H-EXAMPL.") {
		t.Errorf("the wake is not listed under its entry:\n%s", state)
	}
	if strings.Contains(state, "<wake ") {
		t.Errorf("the state lists a wake as a fired <wake> block:\n%s", state)
	}
}

func TestAWakeOutlivesTheEntryItWasSetForAndStaysInTheState(t *testing.T) {
	base := time.Date(2026, 10, 15, 3, 44, 0, 0, time.UTC)
	c, _, _ := timed(t, base)
	booked, err := c.Store.OpenEntry(store.EntryInput{
		Title: "Book JetBlue B6 977 on Nov 5", Carrier: store.HolderYou})
	if err != nil {
		t.Fatal(err)
	}
	set := c.setWake(schema.WakeArgs{Kind: "exact",
		At:     base.Add(23 * time.Hour).Format(time.RFC3339),
		Prompt: "Remind the owner to decide on JetBlue H-EXAMPL.", Entry: booked.ID})
	if set.Status != WakeSet {
		t.Fatalf("wake answered %+v", set)
	}
	loose := c.setWake(schema.WakeArgs{Kind: "clock",
		At: base.Add(5 * time.Minute).Format(time.RFC3339), Prompt: "Stretch."})
	if loose.Status != WakeSet {
		t.Fatalf("wake answered %+v", loose)
	}

	settled := c.settleEntry(schema.SettleArgs{Entry: booked.ID, Outcome: "completed",
		How: "Booked, confirmation H-EXAMPL."})
	if settled.Status != Settled || len(settled.Wakes) != 1 || settled.Wakes[0] != set.Wake {
		t.Fatalf("settle answered %+v, want it to name %s", settled, set.Wake)
	}

	state := stateOf(t, c)
	if strings.Contains(state, booked.ID) {
		t.Errorf("a settled entry is in the state:\n%s", state)
	}
	for _, want := range []string{"wake " + set.Wake + ", next ", "JetBlue H-EXAMPL",
		"wake " + loose.Wake + ", next ", "Stretch."} {
		if !strings.Contains(state, want) {
			t.Errorf("the state does not list %q:\n%s", want, state)
		}
	}
}

func TestAWakeOrASpawnForAnEntryThatIsNotOpenIsRefused(t *testing.T) {
	base := time.Date(2026, 10, 15, 3, 44, 0, 0, time.UTC)
	c, _, _ := timed(t, base)
	closed, err := c.Store.OpenEntry(store.EntryInput{Title: "Done with"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.CloseEntry(closed.ID, store.EntryCompleted, "done"); err != nil {
		t.Fatal(err)
	}
	at := base.Add(time.Hour).Format(time.RFC3339)
	for _, named := range []string{closed.ID, "entry-nobody-wrote"} {
		out := c.setWake(schema.WakeArgs{Kind: "clock", At: at, Prompt: "x", Entry: named})
		if out.Status != schema.StatusRefused || out.Reason != schema.ReasonEntryNotOpen {
			t.Errorf("a wake for %s answered %+v", named, out)
		}
		if word := instructs(out.Detail); word != "" {
			t.Errorf("the refusal tells the model what to do (%q): %s", word, out.Detail)
		}
	}
	if standing, _ := c.Store.StandingWakes(); len(standing) != 0 {
		t.Fatalf("a refused wake is on the clock: %+v", standing)
	}

	span, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Spawn(context.Background(), span.ID, closed.ID, "Aviemore", "find the room")
	if !errors.Is(err, runner.ErrEntryNotOpen) {
		t.Fatalf("a spawn for a closed entry returned %v", err)
	}
}

func TestASpawnForAnEntryStampsTheWorkerWithIt(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := c.Store.OpenEntry(store.EntryInput{Title: "Aviemore is booked", TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.OpenEntry(store.EntryInput{Title: "Skye is booked", TaskID: span.ID}); err != nil {
		t.Fatal(err)
	}
	id, err := c.Spawn(context.Background(), span.ID, first.ID, "Aviemore", "find the room")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	step, err := c.Store.GetStep(id)
	if err != nil {
		t.Fatal(err)
	}
	if step.EntryID != first.ID {
		t.Fatalf("the worker names %q, want %s, the entry its spawn named", step.EntryID, first.ID)
	}
}

func TestTheOwnersEntriesComeFirstAndHolderIsWhoseMoveIsNext(t *testing.T) {
	c := loop(t)
	mine := c.owe(schema.OweArgs{Title: "Tell the owner when the refund posts",
		Holder: "you"}, "")
	theirs := c.owe(schema.OweArgs{Title: "The owner picks a fare", Holder: "Owner"}, "")
	if mine.Status != OweOpened || theirs.Status != OweOpened {
		t.Fatalf("owe answered %+v and %+v", mine, theirs)
	}
	rows, _, err := tools.Books(c.Store)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Entry != theirs.Entry || rows[0].Holder != store.HolderOwner ||
		rows[1].Entry != mine.Entry || rows[1].Holder != store.HolderYou {
		t.Fatalf("the open list is %+v", rows)
	}

	moved := c.owe(schema.OweArgs{Entry: theirs.Entry, Title: "The owner picks a fare",
		Holder: "you"}, "")
	if moved.Status != OweRewritten || strings.Join(moved.Changed, " ") != "holder" {
		t.Fatalf("the rewrite answered %+v", moved)
	}
	kept := c.owe(schema.OweArgs{Entry: mine.Entry, Title: "Tell the owner when the refund posts"}, "")
	if strings.Contains(strings.Join(kept.Changed, " "), "holder") {
		t.Errorf("a rewrite that gave no holder changed it: %+v", kept)
	}
}
