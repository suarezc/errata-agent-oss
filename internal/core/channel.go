package core

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"errata-agent/internal/notify"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

const ChannelMessages = 10

const CancelAckGoal = 80

type Applied struct {
	N      int    `json:"n"`
	Kind   string `json:"kind"`
	TaskID string `json:"taskId,omitempty"`
}

type Inbound struct {
	Things []Applied
}

func (i Inbound) Kind() string {
	if len(i.Things) == 0 {
		return ""
	}
	return i.Things[0].Kind
}

func (i Inbound) Kinds() []string {
	out := make([]string, 0, len(i.Things))
	for _, thing := range i.Things {
		out = append(out, thing.Kind)
	}
	return out
}

func (i Inbound) TaskID() string {
	for _, thing := range i.Things {
		if strings.TrimSpace(thing.TaskID) != "" {
			return thing.TaskID
		}
	}
	return ""
}

func (c *Core) Inbound(ctx context.Context, channel, text string) (Inbound, error) {
	return c.InboundFrom(ctx, channel, text, Under{})
}

func (c *Core) InboundFrom(ctx context.Context, channel, text string, under Under) (Inbound, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(under.Arrived) == 0 {
		return Inbound{}, errors.New("there was nothing to read in that message")
	}
	return c.inboundLoop(ctx, channel, text, under)
}

func (c *Core) ownerZone() string {
	if owner, err := c.Store.GetOwner(); err == nil {
		return owner.Timezone
	}
	return ""
}

func (c *Core) ownerTime() string {
	return prompts.InZone(c.now(), c.ownerZone()).Format(prompts.MomentFormat)
}

func (c *Core) channelMessages(limit int) []ChannelMessage {
	events := []store.Event{}
	for _, eventType := range []string{notify.EventInbound, notify.EventOutbound} {
		found, err := c.Store.EventsOfType(eventType, 2*limit)
		if err != nil {
			continue
		}
		events = append(events, c.Store.WithoutDoubles(found)...)
	}
	sort.Slice(events, func(i, j int) bool { return events[i].ID < events[j].ID })
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	out := make([]ChannelMessage, 0, len(events))
	for _, event := range events {
		var payload struct {
			Kind   string `json:"kind"`
			TaskID string `json:"taskId"`
			Text   string `json:"text"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		message := ChannelMessage{
			From: FromAgent, Kind: payload.Kind,
			TaskID: payload.TaskID, Text: payload.Text, At: event.At,
		}
		if event.Type == notify.EventInbound {

			message.From, message.Kind = FromOwner, ""
		}
		out = append(out, message)
	}
	return out
}
