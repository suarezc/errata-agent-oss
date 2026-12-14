package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	approvepage "errata-agent/approve"
	"errata-agent/internal/core"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func (c *client) setOwner(update map[string]any) store.Owner {
	c.t.Helper()
	var owner store.Owner
	c.do(http.MethodPut, "/owner", update, http.StatusOK, &owner)
	return owner
}

func TestTheOwnerProfileReachesEveryPromptAndTheLogSaysOnlyWhatMoved(t *testing.T) {
	c := newClient(t, spendScript()...)

	var empty store.Owner
	c.do(http.MethodGet, "/owner", nil, http.StatusOK, &empty)
	if empty.Name != "" {
		t.Fatalf("a fresh server knows somebody: %+v", empty)
	}

	owner := c.setOwner(map[string]any{
		"name": "Alex Rivera", "email": "alex@errata.example",
		"phone": "+1 561 555 0134", "city": "East Peoria", "region": "IL",
		"timezone": "America/New_York",
		"notes":    "I prefer Cinemark. No seafood.",
	})
	if owner.Name != "Alex Rivera" || owner.Timezone != "America/New_York" {
		t.Fatalf("owner = %+v", owner)
	}

	events, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	var updated store.Event
	for _, e := range events {
		if e.Type == core.EventOwnerUpdated {
			updated = e
		}
	}
	if updated.Type == "" {
		t.Fatal("no owner.updated event")
	}
	var payload struct {
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(updated.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Fields) != 7 {
		t.Errorf("fields = %v", payload.Fields)
	}
	for _, secret := range []string{"Alex Rivera", "561", "Cinemark", "errata.example"} {
		if strings.Contains(string(updated.Payload), secret) {
			t.Errorf("the event carries a value, not just a field name: %s", updated.Payload)
		}
	}

	c.setOwner(map[string]any{"phone": "+1 561 555 0199"})
	events, _ = c.store.AllEvents()
	last := events[len(events)-1]
	if last.Type != core.EventOwnerUpdated || !strings.Contains(string(last.Payload), "phone") {
		t.Fatalf("last event = %s %s", last.Type, last.Payload)
	}
	var after store.Owner
	c.do(http.MethodGet, "/owner", nil, http.StatusOK, &after)
	if after.Name != "Alex Rivera" || after.Phone != "+1 561 555 0199" {
		t.Errorf("owner = %+v", after)
	}

	task := c.ingest(spendBrief)
	c.core.Wait()
	thread := c.thread(task.ID)
	found := false
	for _, step := range thread.Steps {
		for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
			whole := turn.System + turn.Prompt
			if strings.Contains(whole, "name: Alex Rivera") &&
				strings.Contains(whole, "I prefer Cinemark") {
				found = true
			}
		}
	}
	if !found {
		t.Error("no worker was told who it is working for")
	}

	for _, turn := range c.turns("/tasks/" + task.ID + "/turns") {
		if turn.Seat == turnlog.SeatWriter &&
			strings.Contains(turn.System+turn.Prompt, "name: Alex Rivera") {
			t.Errorf("the writer was handed the profile: %q", turn.Prompt)
		}
	}
}

func TestTheOwnersPageReadsTheDocumentAndCannotWriteIt(t *testing.T) {
	c := newClient(t)
	var files []store.PreferenceFile
	c.do(http.MethodGet, "/preferences", nil, http.StatusOK, &files)

	for _, gone := range []struct {
		method, path string
		want         int
		body         any
	}{
		{http.MethodPost, "/preferences", http.StatusMethodNotAllowed,
			map[string]any{"text": "book aisle seats"}},
		{http.MethodGet, "/memories", http.StatusNotFound, nil},
		{http.MethodPost, "/memories/m1/keep", http.StatusNotFound, nil},
		{http.MethodPost, "/memories/m1/forget", http.StatusNotFound, nil},
		{http.MethodDelete, "/memories/m1", http.StatusNotFound, nil},
	} {
		c.do(gone.method, gone.path, gone.body, gone.want, nil)
	}
	for _, control := range []string{"add-memory", "new-memory", "data-keep", "data-forget"} {
		if strings.Contains(approvepage.HTML, control) {
			t.Errorf("the owner's page still carries %q, a control that writes a memory",
				control)
		}
	}
}

func TestATimezoneThatIsNotAPlaceIsRefusedWithTheNameThatWouldWork(t *testing.T) {
	c := newClient(t)
	c.setOwner(map[string]any{"name": "Alex Rivera", "timezone": "America/New_York"})

	for _, refused := range []string{"Mars/Olympus", "EST"} {
		message := c.errorFrom(http.MethodPut, "/owner",
			map[string]any{"timezone": refused}, http.StatusBadRequest)
		if !strings.Contains(message, core.TimezoneHint) {
			t.Errorf("%q was refused with %q, which does not say what would work",
				refused, message)
		}
		if !strings.Contains(message, refused) {
			t.Errorf("%q was refused with %q, which does not say what was wrong", refused, message)
		}
	}

	var owner store.Owner
	c.do(http.MethodGet, "/owner", nil, http.StatusOK, &owner)
	if owner.Timezone != "America/New_York" {
		t.Errorf("timezone = %q", owner.Timezone)
	}

	if after := c.setOwner(map[string]any{"timezone": "Europe/Lisbon"}); after.Timezone != "Europe/Lisbon" {
		t.Errorf("a timezone that is a place was refused: %+v", after)
	}
}
