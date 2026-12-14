package core

import (
	"errata-agent/internal/store"
)

const (
	EventPreferencesTended = "preferences.tended"

	EventTendFailed = "preferences.tend_failed"

	EventPreferenceFiled = store.EventPreferenceFiled

	EventMemoryCommitFailed = store.EventMemoryCommitFailed

	EventPreferencesNotIndexed = "preferences.index_failed"

	EventPreferenceRemoved = "preferences.removed"
)

const EventProfileSkipped = "owner.update_skipped"

func (c *Core) commitMemory(message string) {
	if err := c.Store.CommitMemory(message); err != nil {
		_ = c.Store.Append(EventMemoryCommitFailed, store.EventIDs{}, map[string]any{
			"message": message, "why": err.Error(),
		})
	}
}

func (c *Core) commitApart(owner *store.Store, message string) {
	if err := owner.CommitMemory(message); err != nil {
		_ = c.Store.Append(EventMemoryCommitFailed, store.EventIDs{}, map[string]any{
			"message": message, "why": err.Error(),
		})
	}
}

func (c *Core) readBack() { _, _ = c.Store.ReadBackEdits() }
