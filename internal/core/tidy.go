package core

import (
	"encoding/json"
	"fmt"
	"time"

	"errata-agent/internal/store"
)

const (
	EventMemoryRemoved = "memory.removed"

	EventStandingMerged = "standing.merged"

	EventStandingDeleted = store.EventStandingDeleted

	DroppedHandEdit = "hand-edit"
)

// handEditMarks is, for each document and preference file, the date and the
// event of each hand edit, as the writer is shown them.
func (c *Core) handEditMarks() map[string][]string {
	out := map[string][]string{}
	events, err := c.Store.EventsOfTypesAfter(0, []string{store.EventStandingHandEdited,
		store.EventPreferencesHandEdited})
	if err != nil {
		return out
	}
	for _, event := range events {
		var payload struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		id := payload.ID
		if standing := idOf(event.StandingID); standing != "" {
			id = standing
		}
		if id == "" {
			continue
		}
		out[id] = append(out[id], fmt.Sprintf("%s (event %d)", c.dayOf(event.At), event.ID))
	}
	return out
}

func (c *Core) dayOf(at string) string {
	stamp, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return c.ownerDay(stamp)
}
