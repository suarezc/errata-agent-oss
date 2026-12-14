package store

import (
	"encoding/json"
	"strings"
	"time"
)

// An outbound row with an empty sid and no channel is WhatsApp's copy of a message
// it did not send. Readers skip it when the sending channel's row is beside it.
// The row stays on the record.

const DoubledWindow = time.Second

const unsentChannel = "whatsapp"

type Said struct {
	At     time.Time
	TaskID string
	Text   string

	Unsent bool

	Carried bool
}

// Doubled is the one rule every reader uses: one is an unsent copy, and near holds
// a row with the same text and task, sent on a named channel, within DoubledWindow.
func Doubled(one Said, near []Said) bool {
	if !one.Unsent {
		return false
	}
	for _, other := range near {
		if !other.Carried || other.Text != one.Text || other.TaskID != one.TaskID {
			continue
		}
		gap := other.At.Sub(one.At)
		if gap < 0 {
			gap = -gap
		}
		if gap <= DoubledWindow {
			return true
		}
	}
	return false
}

func SaidOfEvent(event Event) (Said, bool) {
	if event.Type != MessageEvents.Outbound {
		return Said{}, false
	}
	var payload struct {
		SID      *string         `json:"sid"`
		Channel  string          `json:"channel"`
		Channels json.RawMessage `json:"channels"`
		TaskID   string          `json:"taskId"`
		Text     string          `json:"text"`
	}
	if json.Unmarshal(event.Payload, &payload) != nil {
		return Said{}, false
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
	if err != nil {
		return Said{}, false
	}
	var channels []string
	_ = json.Unmarshal(payload.Channels, &channels)
	one := Said{At: at, TaskID: payload.TaskID, Text: payload.Text}
	if one.TaskID == "" && event.TaskID != nil {
		one.TaskID = *event.TaskID
	}
	one.Unsent = payload.SID != nil && *payload.SID == "" && payload.Channel == "" &&
		payload.Channels == nil
	one.Carried = payload.Channel != "" || len(channels) > 0
	return one, true
}

func saidOfMessage(m Message) (Said, bool) {
	if m.Author != AuthorAgent {
		return Said{}, false
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(m.At))
	if err != nil {
		return Said{}, false
	}
	return Said{
		At: at, TaskID: m.TaskID, Text: m.Body,
		Unsent:  m.Channel == unsentChannel,
		Carried: m.Channel != "" && m.Channel != unsentChannel,
	}, true
}

func (s *Store) WithoutDoubles(events []Event) []Event {
	out := make([]Event, 0, len(events))
	for _, event := range events {
		if one, ok := SaidOfEvent(event); ok && one.Unsent && s.doubledEvent(event.ID, one) {
			continue
		}
		out = append(out, event)
	}
	return out
}

func (s *Store) doubledEvent(id int64, one Said) bool {
	found, err := s.EventsBetween(Stamp(one.At.Add(-DoubledWindow)),
		Stamp(one.At.Add(DoubledWindow+time.Millisecond)), []string{MessageEvents.Outbound})
	if err != nil {
		return false
	}
	near := make([]Said, 0, len(found))
	for _, event := range found {
		if event.ID == id {
			continue
		}
		if other, ok := SaidOfEvent(event); ok {
			near = append(near, other)
		}
	}
	return Doubled(one, near)
}

func (s *Store) withoutDoubledMessages(messages []Message) ([]Message, error) {
	out := make([]Message, 0, len(messages))
	for _, m := range messages {
		one, ok := saidOfMessage(m)
		if !ok || !one.Unsent {
			out = append(out, m)
			continue
		}
		rows, err := s.q.Query("SELECT "+messageColumns+
			" FROM messages WHERE author = ? AND at >= ? AND at <= ? AND observation_id != ?",
			AuthorAgent, Stamp(one.At.Add(-DoubledWindow)), Stamp(one.At.Add(DoubledWindow)),
			m.ObservationID)
		if err != nil {
			return nil, err
		}
		found, err := scanMessages(rows, false)
		if err != nil {
			return nil, err
		}
		near := make([]Said, 0, len(found))
		for _, other := range found {
			if said, ok := saidOfMessage(other); ok {
				near = append(near, said)
			}
		}
		if !Doubled(one, near) {
			out = append(out, m)
		}
	}
	return out, nil
}

func doubledIn(events []Said) []bool {
	byText := map[string][]Said{}
	for _, one := range events {
		if one.Carried {
			byText[one.Text] = append(byText[one.Text], one)
		}
	}
	out := make([]bool, len(events))
	for i, one := range events {
		out[i] = Doubled(one, byText[one.Text])
	}
	return out
}
