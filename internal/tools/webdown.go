package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"

	"errata-agent/internal/store"
)

const (
	EventWebDown = "web.down"
	EventWebUp   = "web.up"
)

const downTextChars = 2000

// IndexRefused is an index's answer with a status other than 200.
type IndexRefused struct {
	Index  string
	Status int
	Text   string
	said   string
}

func (e *IndexRefused) Error() string { return e.said }

var quotaText = regexp.MustCompile(`(?i)quota|credit|balance|billing|monthly`)

// Down is true for a refusal that lasts until the account is paid, re-keyed or its
// quota resets: 401, 402, 403, or 429 with a quota body. A per-second 429 is not one.
func (e *IndexRefused) Down() bool {
	switch e.Status {
	case 401, 402, 403:
		return true
	case 429:
		return quotaText.MatchString(e.Text)
	}
	return false
}

func outage(err error) (*IndexRefused, bool) {
	var refused *IndexRefused
	if errors.As(err, &refused) && refused.Down() {
		return refused, true
	}
	return nil, false
}

// IndexState is an index's outage state as the last web.down or web.up for it says.
type IndexState struct {
	Index  string `json:"index"`
	State  string `json:"state"`
	Since  string `json:"since,omitempty"`
	Status int    `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
}

const (
	IndexUp   = "up"
	IndexDown = "down"
)

type indexMark struct {
	Index  string `json:"index"`
	Status int    `json:"status"`
	Text   string `json:"text"`
}

const stateLookback = 50

func ReadIndexState(db *store.Store, index string) IndexState {
	out := IndexState{Index: index, State: IndexUp}
	if db == nil || index == "" {
		return out
	}
	down, mark := lastMark(db, EventWebDown, index)
	up, _ := lastMark(db, EventWebUp, index)
	switch {
	case down != nil && (up == nil || down.ID > up.ID):
		out.State, out.Since = IndexDown, down.At
		out.Status, out.Text = mark.Status, mark.Text
	case up != nil:
		out.Since = up.At
	}
	return out
}

func lastMark(db *store.Store, eventType, index string) (*store.Event, indexMark) {
	events, err := db.EventsOfType(eventType, stateLookback)
	if err != nil {
		return nil, indexMark{}
	}
	for i := range events {
		var mark indexMark
		if json.Unmarshal(events[i].Payload, &mark) == nil && mark.Index == index {
			return &events[i], mark
		}
	}
	return nil, indexMark{}
}

// marking keeps two parallel calls from writing the same web.down or web.up twice.
var marking sync.Mutex

func (s *Set) ids() store.EventIDs { return store.EventIDs{TaskID: s.TaskID, StepID: s.StepID} }

func (s *Set) markDown(refused *IndexRefused) {
	if s.Store == nil {
		return
	}
	marking.Lock()
	defer marking.Unlock()
	if ReadIndexState(s.Store, refused.Index).State == IndexDown {
		return
	}
	text := refused.Text
	if runes := []rune(text); len(runes) > downTextChars {
		text = string(runes[:downTextChars])
	}
	_ = s.Store.Append(EventWebDown, s.ids(),
		indexMark{Index: refused.Index, Status: refused.Status, Text: text})
}

func (s *Set) markUp(index string) {
	if s.Store == nil {
		return
	}
	marking.Lock()
	defer marking.Unlock()
	was := ReadIndexState(s.Store, index)
	if was.State != IndexDown {
		return
	}
	_ = s.Store.Append(EventWebUp, s.ids(), map[string]any{
		"index": index, "downSince": was.Since, "downStatus": was.Status})
}

func refusedBy(index, name string, status int, body []byte, limit int, extra string) *IndexRefused {
	text := braveText(string(body))
	detail := text
	if runes := []rune(detail); len(runes) > limit {
		detail = string(runes[:limit])
	}
	said := fmt.Sprintf("the web search was refused: %s answered %d", name, status)
	said += extra
	if detail != "" {
		said += ": " + detail
	}
	return &IndexRefused{Index: index, Status: status, Text: text, said: said}
}
