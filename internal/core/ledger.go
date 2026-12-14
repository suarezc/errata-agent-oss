package core

import (
	"strings"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	EventLedgerOpened  = "ledger.opened"
	EventLedgerUpdated = "ledger.updated"
	EventLedgerSettled = "ledger.settled"
)

func (c *Core) owe(in schema.OweArgs, span string) schema.OweResult {
	if in.Entry != "" {
		return c.rewriteEntry(in)
	}
	var entry store.Entry
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		entry, err = tx.OpenEntry(store.EntryInput{
			Title: in.Title, Description: in.Description, Carrier: holderOf(in.Holder),
			BlockedBy: in.BlockedBy, Anchor: in.Anchor, TaskID: span,
		})
		if err != nil {
			return err
		}
		if status := store.EntryStatus(in.Status); status == store.EntryInProgress {
			if moved, err := tx.UpdateEntry(entry.ID, store.EntryPatch{Status: &status}); err == nil {
				entry = moved
			}
		}
		return tx.Append(EventLedgerOpened, store.EventIDs{}, map[string]any{
			"entry": entry.ID, "image": entry,
		})
	}); err != nil {
		return schema.OweResult{Status: schema.StatusError, Detail: err.Error()}
	}
	return schema.OweResult{Status: OweOpened, Entry: entry.ID}
}

const (
	OweOpened    = "opened"
	OweRewritten = "rewritten"
	Settled      = "settled"
)

func (c *Core) rewriteEntry(in schema.OweArgs) schema.OweResult {
	before, err := c.Store.GetEntry(in.Entry)
	if err != nil {
		return schema.OweResult{Status: schema.StatusNotFound, Entry: in.Entry}
	}
	patch := store.EntryPatch{
		Title: &in.Title, Description: &in.Description,
		BlockedBy: &in.BlockedBy, Anchor: &in.Anchor,
	}
	if in.Holder != "" {
		holder := holderOf(in.Holder)
		patch.Carrier = &holder
	}
	if status := store.EntryStatus(in.Status); status.Open() {
		patch.Status = &status
	}
	var after store.Entry
	var changed []string
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		after, err = tx.UpdateEntry(in.Entry, patch)
		if err != nil {
			return err
		}
		changed = entryChanges(before, after)
		return tx.Append(EventLedgerUpdated, store.EventIDs{}, map[string]any{
			"entry": after.ID, "changed": changed,
			"before": before,
		})
	}); err != nil {
		return schema.OweResult{Status: schema.StatusError, Entry: in.Entry,
			Detail: err.Error()}
	}
	return schema.OweResult{Status: OweRewritten, Entry: after.ID, Changed: changed}
}

func (c *Core) settleEntry(in schema.SettleArgs) schema.SettleResult {
	if in.Entry == "" {
		return schema.SettleResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven}
	}
	var entry store.Entry
	err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		entry, err = tx.CloseEntry(in.Entry, store.EntryStatus(in.Outcome), in.How)
		if err != nil {
			return err
		}
		return wroteSettled(tx, entry)
	})
	if err != nil {
		if _, missing := c.Store.GetEntry(in.Entry); missing != nil {
			return schema.SettleResult{Status: schema.StatusNotFound, Entry: in.Entry}
		}
		return schema.SettleResult{Status: schema.StatusError, Entry: in.Entry,
			Detail: err.Error()}
	}
	out := schema.SettleResult{Status: Settled, Entry: entry.ID,
		Outcome: string(entry.Status), How: strings.TrimRight(entry.ClosedHow, ". ")}
	if wakes, err := c.Store.StandingWakesFor(entry.ID); err == nil {
		for _, wake := range wakes {
			out.Wakes = append(out.Wakes, wake.ID)
		}
	}
	return out
}

func holderOf(said string) string {
	if strings.EqualFold(strings.TrimSpace(said), store.HolderOwner) {
		return store.HolderOwner
	}
	return store.HolderYou
}

func (c *Core) entryUnder(taskID string) string { return c.Store.EntryUnder(taskID) }

func wroteSettled(tx *store.Store, entry store.Entry) error {
	return tx.Append(EventLedgerSettled, store.EventIDs{}, map[string]any{
		"entry": entry.ID, "outcome": string(entry.Status), "how": entry.ClosedHow,
		"image": entry,
	})
}

func entryChanges(before, after store.Entry) []string {
	changed := []string{}
	for _, field := range []struct {
		name        string
		was, stands string
	}{
		{"title", before.Title, after.Title},
		{"description", before.Description, after.Description},
		{"status", string(before.Status), string(after.Status)},
		{"holder", before.Holder(), after.Holder()},
		{"blockedBy", strings.Join(before.BlockedBy, " "), strings.Join(after.BlockedBy, " ")},
		{"anchor", before.Anchor, after.Anchor},
	} {
		if field.was != field.stands {
			changed = append(changed, field.name)
		}
	}
	return changed
}
