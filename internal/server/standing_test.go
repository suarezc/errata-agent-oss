package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const maintained = "Dinner is the open question: three restaurants are shortlisted (a1) " +
	"and none is booked. Nothing else has been decided."

const tripBrief = "NYC, Oct 10–14, two of us, mid budget, no seafood"

const shortlistAsk = "shortlist three restaurants for the trip"

const shortlistBody = "Lucia — Williamsburg\nMisi — Williamsburg\nRosetta — Flatiron"

func tripScript(rules ...model.MockRule) []model.MockRule {
	return append(append([]model.MockRule{}, rules...), telling(shortlistAsk,
		"Shortlisted Lucia, Mina and Rosetta, all a short ride from the hotel. None is booked.")...)
}

func (c *client) standingOf(title, brief string) store.StandingDocument {
	c.t.Helper()
	var document store.StandingDocument
	c.do(http.MethodPost, "/standing",
		map[string]any{"title": title, "brief": brief}, http.StatusOK, &document)
	return document
}

func (c *client) ask(goal string) store.Task {
	c.t.Helper()
	var task store.Task
	c.do(http.MethodPost, "/tasks",
		map[string]any{"goal": goal, "constraints": map[string]any{}}, http.StatusOK, &task)
	return task
}

func (c *client) standingView(id string) core.StandingView {
	c.t.Helper()
	var view core.StandingView
	c.do(http.MethodGet, "/standing/"+id, nil, http.StatusOK, &view)
	return view
}

func closed(thread core.Thread) bool {
	return thread.Task.Status == store.TaskClosed || thread.Task.Status == store.TaskCancelled
}

func eventsOfType(events []store.Event, kind string) []store.Event {
	out := []store.Event{}
	for _, event := range events {
		if event.Type == kind {
			out = append(out, event)
		}
	}
	return out
}

func TestTheNextTaskIsWrittenAgainstWhatIsStanding(t *testing.T) {
	const museums = "now do the museums"

	dir := t.TempDir()
	document := seedStanding(t, dir, "New York trip", tripBrief)
	seedNotes(t, dir, document.ID, maintained)
	c := newClientIn(t, dir, append([]model.MockRule{
		{When: museums, Unless: `name="standing_list"`,
			Call: model.Calls("standing_list", `{}`)},
		{When: museums, Unless: `name="read"`,
			Call: model.Calls("read", `{"id":"`+document.ID+`"}`)},
		{When: museums, Reply: "Read the trip document: dinner is still the open question."},
	}, tripScript()...)...)
	second := c.ask(museums)
	c.waitFor(second.ID, "the second task to close", closed)

	thread := c.thread(second.ID)
	if len(thread.Steps) != 1 || thread.Steps[0].Status != store.StepDone {
		t.Fatalf("the second task's steps = %+v", thread.Steps)
	}
	read, listed := "", ""
	for _, turn := range c.turns("/steps/" + thread.Steps[0].ID + "/turns") {
		switch turn.ToolName {
		case "standing_list":
			listed = turn.ToolOutput
		case "read":
			read = turn.ToolOutput
		}
	}
	if listed == "" {
		t.Error("the step never listed the standing documents")
	}
	if !strings.Contains(listed, document.ID) || !strings.Contains(listed, "New York trip") {
		t.Errorf("standing_list does not name the trip document:\n%s", listed)
	}
	if strings.Contains(listed, maintained) {
		t.Errorf("the notes are in the list:\n%s", listed)
	}
	if read == "" {
		t.Fatal("the step never read the document standing_list named")
	}

	if !strings.Contains(read, maintained) {
		t.Errorf("what read answered does not carry the notes:\n%s", read)
	}
}

func (c *client) standingList() []core.StandingListing {
	c.t.Helper()
	var listing []core.StandingListing
	c.do(http.MethodGet, "/standing", nil, http.StatusOK, &listing)
	return listing
}

func TestTheStandingListEditingAndArchiving(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	trip, err := db.CreateStandingDocument(store.StandingInput{
		Title: "New York trip", Brief: tripBrief})
	if err != nil {
		t.Fatal(err)
	}
	shop, err := db.CreateStandingDocument(store.StandingInput{
		Title: "Shirt store", Brief: "print-on-demand shirts"})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	c := newClientIn(t, dir, tripScript()...)
	task := c.ask(shortlistAsk)
	c.waitFor(task.ID, "the task to close", closed)

	listing := c.standingList()
	if len(listing) != 2 {
		t.Fatalf("standing documents = %+v", listing)
	}
	byID := map[string]core.StandingListing{}
	for _, one := range listing {
		byID[one.ID] = one
	}

	if byID[trip.ID].Title != "New York trip" || byID[shop.ID].Title != "Shirt store" {
		t.Errorf("the rail lists %+v and %+v", byID[trip.ID], byID[shop.ID])
	}

	var updated store.StandingDocument
	c.do(http.MethodPut, "/standing/"+trip.ID,
		map[string]any{"brief": "NYC, three of us now"}, http.StatusOK, &updated)
	if updated.Brief != tripBrief || updated.Version != 0 {
		t.Fatalf("an update wrote a brief, or the old brief no longer reads: %+v", updated)
	}
	if view := c.standingView(trip.ID); view.Document.Brief != tripBrief {
		t.Fatalf("the old brief no longer reads: %+v", view.Document)
	}
	c.do(http.MethodPut, "/standing/"+trip.ID,
		map[string]any{"notes": "Three of us now, and nothing is booked."},
		http.StatusOK, &updated)
	if updated.Version != 1 {
		t.Fatalf("after the owner's notes: %+v", updated)
	}
	var history []core.StandingVersion
	c.do(http.MethodGet, "/standing/"+trip.ID+"/history", nil, http.StatusOK, &history)
	if len(history) != 1 || history[0].By != core.ByOwner {
		t.Fatalf("history = %+v", history)
	}

	var completed store.StandingDocument
	c.do(http.MethodPut, "/standing/"+shop.ID, map[string]any{"status": "completed"},
		http.StatusOK, &completed)
	if !completed.Completed() || completed.Brief != "print-on-demand shirts" {
		t.Fatalf("completed = %+v — completing is not deleting", completed)
	}

	if len(c.standingList()) != 2 {
		t.Error("completing took the document off the owner's list")
	}
	next := c.ask("now do the museums")
	c.waitFor(next.ID, "the next task to close", closed)
	turns := c.turns("/tasks/" + next.ID + "/turns")
	if strings.Contains(turns[0].Prompt, "Shirt store") &&
		!strings.Contains(turns[0].Prompt, `title="Shirt store" kind="workstream" status="completed"`) {
		t.Errorf("a completed document is shown as active:\n%s", turns[0].Prompt)
	}

	c.do(http.MethodGet, "/standing/d99", nil, http.StatusNotFound, nil)

	if made := c.standingOf("Kyoto ryokan", "Dec 8 to 11, private bath"); made.Brief != "" {
		t.Errorf("a new document stored a brief: %+v", made)
	}

	if message := c.errorFrom(http.MethodPost, "/standing",
		map[string]any{"brief": "no title"}, http.StatusBadRequest); !strings.Contains(
		message, "title") {
		t.Errorf("a titleless document was refused with: %s", message)
	}

	page := c.raw(http.MethodGet, "/")
	for _, want := range []string{`id="standing"`, `id="new-standing"`, `id="standing-sources"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page has no %s", want)
		}
	}
}

func seedStanding(t *testing.T, dir, title, brief string) store.StandingDocument {
	t.Helper()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	document, err := db.CreateStandingDocument(store.StandingInput{Title: title, Brief: brief})
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func seedNotes(t *testing.T, dir, id, notes string) {
	t.Helper()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := db.UpdateStandingDocument(id, store.StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
}
