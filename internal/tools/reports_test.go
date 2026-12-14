package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

// A tool result says what happened and never what to do next.
var instructing = []string{
	"google-login", "errata-agent", " runs ", "write it", "give it", "try ", "retry",
	"should", "must", "please", "instead", "ask ", "Ask ",
}

func saysWhatToDo(text string) string {
	for _, word := range instructing {
		if strings.Contains(text, word) {
			return word
		}
	}
	return ""
}

func TestTheGoogleAndCalendarRefusalsReportAndDoNotInstruct(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	set := &Set{Store: db, TaskID: "t1"}
	results := []string{ErrNoCalendar, ErrNoMail}
	for _, name := range []string{schema.CalendarEvents, schema.MailSearch, schema.MailRead} {
		out, err := set.Call(context.Background(), name, json.RawMessage(`{"query":"x","id":"y"}`))
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, out)
	}
	if _, err := calendarTime("next tuesday", time.UTC, time.Time{}); err != nil {
		results = append(results, err.Error())
	} else {
		t.Error("prose was read as a date")
	}
	for _, result := range results {
		if word := saysWhatToDo(result); word != "" {
			t.Errorf("the result tells the model what to do (%q): %s", word, result)
		}
	}
}
