package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func TestAnEntryIsOnTheOpenListUntilItIsSettled(t *testing.T) {
	c := loop(t)
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "Tell the owner the moment export controls exist",
		Description: "Promised 2026-09-12 22:09 (m41). He declined filing feedback " +
			"twice — do not re-offer.",
		Carrier: "the loop", Anchor: "m41",
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := openEntries(t, c)
	if len(rows) != 1 || rows[0].Entry != entry.ID ||
		rows[0].Status != string(store.EntryPending) || rows[0].Holder != store.HolderYou ||
		rows[0].Title != "Tell the owner the moment export controls exist" {
		t.Fatalf("the entry is not a line of the open list: %+v", rows)
	}

	if strings.Contains(rows[0].Title, "do not re-offer") {
		t.Errorf("the open list carries the entry's description: %+v", rows[0])
	}
	for _, want := range []string{
		`<entry id="` + entry.ID + `" status="pending" opened="`,
		` carrier="the loop"`, ` anchor="m41"`,
		"<outcome>Tell the owner the moment export controls exist</outcome>",
		"twice — do not re-offer.\n</entry>",
	} {
		if whole := wholeOf(t, tools.ReadRecord(c.Store, entry.ID, nil)); !strings.Contains(whole, want) {
			t.Errorf("the entry read back does not carry %q:\n%s", want, whole)
		}
	}
	state, err := c.State()
	if err != nil || len(state.Ledger) != 1 || state.Ledger[0].ID != entry.ID {
		t.Fatalf("the state's ledger: %+v, %v", state.Ledger, err)
	}

	if _, err := c.Store.CloseEntry(entry.ID, store.EntryCompleted, "told him"); err != nil {
		t.Fatal(err)
	}
	if rows = openEntries(t, c); len(rows) != 0 {
		t.Fatalf("a settled entry is still on the open list: %+v", rows)
	}
	if kept, err := c.Store.GetEntry(entry.ID); err != nil || kept.ClosedHow != "told him" {
		t.Fatalf("the settled entry is not kept: %+v, %v", kept, err)
	}
}

func TestOweWritesTheObligationDownAndItIsOnTheOpenList(t *testing.T) {
	const message = "tell me when export controls exist"
	c := loop(t,
		model.MockRule{
			When: message, Unless: "<call_output>", Times: 1,
			Call: model.Calls("owe", `{"entry":null,`+
				`"title":"Tell the owner the moment export controls exist",`+
				`"description":"Promised 2026-09-12 22:09 (m41). He declined filing `+
				`feedback twice — do not re-offer.","status":null,"holder":"you",`+
				`"blocked_by":null,"anchor":"m41"}`),
		},
		model.MockRule{When: message, Reply: "I'll tell you the day it exists."})

	if _, err := c.Inbound(context.Background(), "whatsapp", message); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	open, err := c.Store.OpenEntries()
	if err != nil || len(open) != 1 {
		t.Fatalf("the ledger is %+v (%v)", open, err)
	}
	if open[0].Carrier != store.HolderYou || open[0].Anchor != "m41" {
		t.Errorf("the entry = %+v", open[0])
	}
	rows := openEntries(t, c)
	if len(rows) != 1 || rows[0].Entry != open[0].ID {
		t.Errorf("the entry is not on the open list: %+v", rows)
	}

	tasks, err := c.Store.ListTasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("the spans are %+v (%v)", tasks, err)
	}
	if open[0].TaskID != tasks[0].ID {
		t.Errorf("the entry names span %q, the run was in %q", open[0].TaskID, tasks[0].ID)
	}

	if rows = openEntries(t, c); len(rows) != 1 || rows[0].Task != tasks[0].ID {
		t.Errorf("the entry's line does not name the span it was written in: %+v", rows)
	}

	events, err := c.Store.EventsOfType(EventLedgerOpened, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("ledger.opened = %d (%v)", len(events), err)
	}
	if !strings.Contains(string(events[0].Payload), open[0].ID) {
		t.Errorf("the event does not name %s: %s", open[0].ID, events[0].Payload)
	}
}

func TestOweWithAnEntryRewritesItInPlace(t *testing.T) {
	const message = "any luck on the visa?"
	c := loop(t, model.MockRule{When: message, Reply: "It's with the consulate."})
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "Get the visa filed", Description: "Promised 2026-09-13 (m9).",
		Carrier: "the loop", Anchor: "m9",
	})
	if err != nil {
		t.Fatal(err)
	}

	c.Models.MockRules = append([]model.MockRule{{
		When: message, Unless: "<call_output>", Times: 1,
		Call: model.Calls("owe", `{"entry":"`+entry.ID+`",`+
			`"title":"Get the owner's visa application filed",`+
			`"description":"Promised 2026-09-13 (m9). The consulate takes walk-ins `+
			`on Thursdays only.","status":"in_progress","holder":"owner",`+
			`"blocked_by":["b2"],"anchor":"m9"}`),
	}}, c.Models.MockRules...)

	if _, err := c.Inbound(context.Background(), "whatsapp", message); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	open, err := c.Store.OpenEntries()
	if err != nil || len(open) != 1 || open[0].ID != entry.ID {
		t.Fatalf("the ledger is %+v (%v) — a rewrite is not a second entry", open, err)
	}
	if open[0].Status != store.EntryInProgress || open[0].Carrier != store.HolderOwner {
		t.Errorf("the entry did not move: %+v", open[0])
	}
	if strings.Join(open[0].BlockedBy, " ") != "b2" {
		t.Errorf("what it waits on = %v", open[0].BlockedBy)
	}

	events, err := c.Store.EventsOfType(EventLedgerUpdated, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("ledger.updated = %d (%v)", len(events), err)
	}
	var rewrite struct {
		Changed []string    `json:"changed"`
		Before  store.Entry `json:"before"`
	}
	if err := json.Unmarshal(events[0].Payload, &rewrite); err != nil {
		t.Fatal(err)
	}
	if strings.Join(rewrite.Changed, " ") != "title description status holder blockedBy" {
		t.Errorf("the event says %v moved", rewrite.Changed)
	}
	if rewrite.Before.Title != "Get the visa filed" ||
		rewrite.Before.Description != "Promised 2026-09-13 (m9)." ||
		rewrite.Before.Status != store.EntryPending || rewrite.Before.Carrier != "the loop" {
		t.Errorf("the before-image is not the entry as it stood: %+v", rewrite.Before)
	}
}

func TestSettleTakesTheEntryOffTheOpenListAndKeepsIt(t *testing.T) {
	const message = "never mind the export thing"

	c := loop(t,
		model.MockRule{
			When: message, Unless: "<call_output>", Times: 1,
			Call: model.Calls("owe", `{"entry":null,`+
				`"title":"Tell the owner the moment export controls exist",`+
				`"description":"Promised 2026-09-12 22:09 (m41). He declined filing `+
				`feedback twice — do not re-offer.","status":null,"holder":"you",`+
				`"blocked_by":null,"anchor":"m41"}`),
		},
		model.MockRule{
			When: message, Times: 1,
			Call: model.Calls("settle",
				`{"entry":"{{entry}}","outcome":"deleted","how":"the owner said never mind"}`),
		},
		model.MockRule{When: message, Reply: "Dropped."})

	if _, err := c.Inbound(context.Background(), "whatsapp", message); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	opened, err := c.Store.EventsOfType(EventLedgerOpened, 10)
	if err != nil || len(opened) != 1 {
		t.Fatalf("ledger.opened = %d (%v)", len(opened), err)
	}
	var wrote struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(opened[0].Payload, &wrote); err != nil {
		t.Fatal(err)
	}
	entry, err := c.Store.GetEntry(wrote.Entry)
	if err != nil {
		t.Fatal(err)
	}

	if rows := openEntries(t, c); len(rows) != 0 {
		t.Errorf("a settled entry is still on the open list: %+v", rows)
	}
	for _, kind := range []string{EventLedgerOpened, EventLedgerSettled} {
		events, err := c.Store.EventsOfType(kind, 10)
		if err != nil || len(events) != 1 {
			t.Fatalf("%s = %d (%v)", kind, len(events), err)
		}
		if !strings.Contains(string(events[0].Payload), entry.ID) {
			t.Errorf("%s does not name %s: %s", kind, entry.ID, events[0].Payload)
		}
	}

	out, err := c.Runner.ToolSet("", "").Run(context.Background(), schema.Read, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	out = wholeOf(t, out)
	for _, want := range []string{
		`<entry id="` + entry.ID + `" status="deleted"`, ` holder="you"`,
		` anchor="m41"`, ` closed="`,
		"<outcome>Tell the owner the moment export controls exist</outcome>",
		"do not re-offer.", "<how>the owner said never mind</how>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("reading %s back does not carry %q:\n%s", entry.ID, want, out)
		}
	}
}

func openEntries(t *testing.T, c *Core) []schema.LedgerRow {
	t.Helper()
	var got schema.LedgerListResult
	if err := json.Unmarshal([]byte(tools.ListLedger(c.Store)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != schema.StatusOK {
		t.Fatalf("ledger_list = %+v", got)
	}
	return got.Entries
}
