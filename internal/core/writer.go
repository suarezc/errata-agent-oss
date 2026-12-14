package core

import (
	"fmt"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

const EventWriterUpdated = "librarian.updated"

const EventWriterDropped = "record.item_dropped"

const EventOnePagerOver = "onepager.over"

const (
	IndexOnePager = "onePager"

	ByRollup = "rollup"
)

const WriterLog = "librarian"

const StoredOnePagerIndex = "facts"

func (c *Core) OnePager() string { return c.indexText(store.KindOnePager) }

func (c *Core) indexText(kind string) string {
	document, err := c.Store.Index(kind)
	if err != nil {
		return ""
	}
	return document.Notes
}

func (c *Core) storeOnePager(ids store.EventIDs, by, text string) {
	_ = c.Store.Tx(func(tx *store.Store) error {
		document, changed, err := tx.WriteIndex(store.KindOnePager, text)
		if err != nil || !changed {
			return err
		}
		ids.StandingID = document.ID
		return tx.Append(EventWriterUpdated, ids, map[string]any{
			"index": StoredOnePagerIndex, "id": document.ID, "version": document.Version,
			"by": by, "chars": len([]rune(document.Notes)),
			"words": prompts.OnePagerWords(document.Notes), "text": document.Notes,
		})
	})
}

func (c *Core) zone() string {
	if owner, err := c.Store.GetOwner(); err == nil {
		return owner.Timezone
	}
	return ""
}

func (c *Core) IndexLine() map[string]any {
	out := map[string]any{}
	out[IndexOnePager] = c.indexLine(store.KindOnePager, prompts.OnePagerWords)
	return out
}

func (c *Core) indexLine(kind string, held func(string) int) map[string]any {
	document, err := c.Store.Index(kind)
	if err != nil {
		return map[string]any{"chars": 0, "words": 0}
	}
	return map[string]any{
		"chars": len([]rune(document.Notes)), "words": held(document.Notes),
		"at": document.UpdatedAt, "version": fmt.Sprint(document.Version),
	}
}
