package core

import (
	"encoding/json"
	"strings"
	"time"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	EventChannelHeld = "channel.held"

	EventChannelReleased = "channel.released"
)

const HeldEvents = 200

func (c *Core) holdForMoment(moment notify.Moment) bool {
	switch moment.Kind {
	case notify.KindMessage:
	default:
		return false
	}
	if strings.TrimSpace(moment.TaskID) == "" {
		return false
	}
	task, err := c.Store.GetTask(moment.TaskID)
	if err != nil || task.NotBefore == nil {
		return false
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(*task.NotBefore))
	if err != nil || !at.After(c.now()) {
		return false
	}
	body, err := json.Marshal(moment)
	if err != nil {
		return false
	}
	until := at.UTC().Format(time.RFC3339)
	if err := c.Store.Append(EventChannelHeld, store.EventIDs{TaskID: task.ID},
		map[string]any{
			"kind": moment.Kind, "until": until, "moment": json.RawMessage(body),
		}); err != nil {

		return false
	}
	return true
}

func (c *Core) releaseHeld(now time.Time) {
	held, err := c.Store.EventsOfType(EventChannelHeld, HeldEvents)
	if err != nil || len(held) == 0 {
		return
	}
	released, err := c.Store.EventsOfType(EventChannelReleased, HeldEvents)
	if err != nil {
		return
	}
	gone := map[int64]bool{}
	for _, event := range released {
		var payload struct {
			Held int64 `json:"held"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil {
			gone[payload.Held] = true
		}
	}

	for i := len(held) - 1; i >= 0; i-- {
		event := held[i]
		if gone[event.ID] {
			continue
		}
		var payload struct {
			Until  string        `json:"until"`
			Kind   string        `json:"kind"`
			Moment notify.Moment `json:"moment"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(payload.Until))
		if err == nil && at.After(now) {
			continue
		}
		c.sayNow(payload.Moment)
		_ = c.Store.Append(EventChannelReleased, store.EventIDs{TaskID: payload.Moment.TaskID},
			map[string]any{"held": event.ID, "kind": payload.Kind, "until": payload.Until})
	}
}

func (c *Core) sayNow(moment notify.Moment) {
	now := c.Push
	now.Held = nil
	now.Say(moment)
}
