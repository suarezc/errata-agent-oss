package core

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func allEvents(t *testing.T, c *Core) []store.Event {
	t.Helper()
	events, err := c.Store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func foldPayload(t *testing.T, event store.Event) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(event.Payload, &out); err != nil {
		t.Fatalf("event %d (%s): %v", event.ID, event.Type, err)
	}
	return out
}

func field(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return value
}

func count(payload map[string]any, key string) int {
	value, _ := payload[key].(float64)
	return int(value)
}

func anchored(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

type foldedTask struct {
	goal, status, notBefore, after string
}

func foldTasks(t *testing.T, events []store.Event) map[string]*foldedTask {
	t.Helper()
	out := map[string]*foldedTask{}
	for _, event := range events {
		id := anchored(event.TaskID)
		payload := foldPayload(t, event)
		switch event.Type {
		case EventTaskCreated:
			out[id] = &foldedTask{goal: field(payload, "goal"), status: string(store.TaskOpen)}
		case EventTaskScheduled:
			out[id].status = string(store.TaskScheduled)
			out[id].notBefore, out[id].after = field(payload, "notBefore"), field(payload, "after")
		case EventTaskStarted:
			out[id].status = string(store.TaskOpen)
		case EventTaskCancelled:
			out[id].status = string(store.TaskCancelled)
		case EventTaskFeedback:
			out[id].goal = strings.TrimSpace(out[id].goal) + "\n\nThe owner said afterwards, " +
				field(payload, "when") + ": " + field(payload, "text")
		}
	}
	return out
}

func TestTheTasksTableIsTheFoldOfItsEvents(t *testing.T) {
	c := loop(t)
	open, err := c.CreateTask("find a table for four", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	later, err := c.CreateTaskAt("book the ferry", store.Constraints{}, nil,
		c.now().Add(72*time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	awaited, err := c.CreateTask("pick the hotel", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.createTask("book the hotel", store.Constraints{}, nil, "", awaited.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Feedback(context.Background(), open.ID, "make it five", ViaChannel); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CancelSaid(awaited.ID, ViaChannel); err != nil {
		t.Fatal(err)
	}
	c.startDue(context.Background(), c.now().Add(96*time.Hour))
	c.Wait()

	folded := foldTasks(t, allEvents(t, c))
	rows, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(folded) {
		t.Errorf("the table holds %d tasks and the events %d", len(rows), len(folded))
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.ID] = true
		want, ok := folded[row.ID]
		if !ok {
			t.Errorf("task %s is in the table and no event created it", row.ID)
			continue
		}
		after := ""
		if row.AfterTaskID != nil {
			after = *row.AfterTaskID
		}
		notBefore := ""
		if row.NotBefore != nil {
			notBefore = *row.NotBefore
		}
		got := foldedTask{goal: row.Goal, status: string(row.Status), notBefore: notBefore,
			after: after}
		if got != *want {
			t.Errorf("task %s:\n table %+v\n fold  %+v", row.ID, got, *want)
		}
	}
	if !seen[later.ID] {
		t.Errorf("the scheduled task %s is missing from the table", later.ID)
	}
}

type foldedDocument struct {
	title, notes string
	version      int
	status       string
}

func foldStanding(t *testing.T, events []store.Event) map[string]*foldedDocument {
	t.Helper()
	out := map[string]*foldedDocument{}
	at := func(id string) *foldedDocument {
		if out[id] == nil {
			out[id] = &foldedDocument{status: store.StatusActive}
		}
		return out[id]
	}
	for _, event := range events {
		payload := foldPayload(t, event)
		switch event.Type {
		case EventStandingCreated:
			at(field(payload, "id")).title = field(payload, "title")
		case EventStandingUpdated, EventWriterUpdated:
			d := at(field(payload, "id"))
			d.version = count(payload, "version")
			d.notes = field(payload, "notes")
			if event.Type == EventWriterUpdated {
				d.notes = field(payload, "text")
			}
			if status := field(payload, "status"); status != "" {
				d.status = status
			}
		case store.EventStandingHandEdited:
			d := at(field(payload, "id"))
			parsed, _ := store.ParseDocument(field(payload, "text"))
			d.title, d.notes, d.version = parsed.Title, parsed.Notes, count(payload, "version")
		}
	}
	return out
}

func TestTheStandingDocumentsAreTheFoldOfTheirEvents(t *testing.T) {
	c := loop(t)
	trip, err := c.CreateStanding("New York trip")
	if err != nil {
		t.Fatal(err)
	}
	first, second := "The flights are held.", "The flights are booked."
	for _, notes := range []*string{&first, &second} {
		if _, err := c.UpdateStanding(trip.ID, store.StandingUpdate{Notes: notes}); err != nil {
			t.Fatal(err)
		}
	}
	gone, err := c.CreateStanding("Old lease")
	if err != nil {
		t.Fatal(err)
	}
	completed := store.StatusCompleted
	if _, err := c.UpdateStanding(gone.ID, store.StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	c.storeOnePager(store.EventIDs{}, ByRollup, "- the owner flies to New York in October")
	c.Wait()

	folded := foldStanding(t, allEvents(t, c))
	rows, err := c.Store.ListStandingDocuments()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if _, ok := folded[row.ID]; !ok && row.ID != store.OwnerID {
			t.Errorf("document %s (%s) is in the table and no event made it", row.ID, row.Title)
		}
	}
	if len(folded) != 3 {
		t.Errorf("the events made %d documents, want 3", len(folded))
	}
	for id, want := range folded {
		row, err := c.Store.GetStandingDocument(id)
		if err != nil {
			t.Errorf("document %s is made by its events and has no row: %v", id, err)
			continue
		}
		if want.title == "" {
			want.title = row.Title
		}
		got := foldedDocument{title: row.Title, notes: row.Notes, version: row.Version,
			status: row.Status}
		if got != *want {
			t.Errorf("document %s:\n table %+v\n fold  %+v", id, got, *want)
		}
	}
}

func TestTheOwnerRowHoldsOnlyFieldsItsEventsSay(t *testing.T) {
	c := loop(t)
	name, zone := "Alex", "America/New_York"
	if _, err := c.SetOwner(store.OwnerUpdate{Name: &name, Timezone: &zone}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetOwnerField("city", "Brooklyn"); err != nil {
		t.Fatal(err)
	}
	said := map[string]bool{}
	for _, event := range allEvents(t, c) {
		if event.Type != EventOwnerUpdated {
			continue
		}
		var payload struct {
			Fields []string `json:"fields"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		for _, field := range payload.Fields {
			said[field] = true
		}
	}
	owner, err := c.Store.GetOwner()
	if err != nil {
		t.Fatal(err)
	}
	held := []string{}
	for _, field := range store.OwnerFields {
		if strings.TrimSpace(*field.Value(&owner)) != "" {
			held = append(held, field.Name)
		}
	}
	sort.Strings(held)
	for _, field := range held {
		if !said[field] {
			t.Errorf("the owner row holds %s and no owner.updated event names it", field)
		}
	}
	if len(held) != 3 {
		t.Errorf("the owner row holds %v, want name, timezone and city", held)
	}
}

var terminalStepEvents = map[string]store.StepStatus{
	EventWorkerDismissed:     store.StepDone,
	EventStepRetired:         store.StepDone,
	EventWorkerStranded:      store.StepFailed,
	EventWorkerFailed:        store.StepFailed,
	runner.EventStepFinished: "",
}

type foldedStep struct {
	task, title, brief, kind string
}

func TestTheStepsTableAgreesWithEveryStepEventThatSaysWhatHappened(t *testing.T) {
	c := loop(t)
	span, err := c.CreateTask("book the room", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	spawned, err := c.spawnWorker(span, "Find the room", "find a room near the venue")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	stranded, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "Book the room", Brief: "book it",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(stranded.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	c.Strand()
	dismissed, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker, Title: "Pay for it", Brief: "pay",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(dismissed.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if landed, err := c.Dismiss(context.Background(), dismissed.ID); err != nil || !landed {
		t.Fatalf("dismiss = %v, %v", landed, err)
	}
	c.Wait()

	created := map[string]foldedStep{}
	ended := map[string]store.StepStatus{}
	for _, event := range allEvents(t, c) {
		step := anchored(event.StepID)
		if event.Type == runner.EventWorkerSpawned {
			payload := foldPayload(t, event)
			created[step] = foldedStep{task: anchored(event.TaskID), title: field(payload, "title"),
				brief: field(payload, "brief"), kind: string(store.KindWorker)}
		}
		status, terminal := terminalStepEvents[event.Type]
		if !terminal {
			continue
		}
		if status == "" {
			status = store.StepStatus(text(foldPayload(t, event), "status"))
		}
		ended[step] = status
	}
	if _, ok := created[spawned.ID]; !ok {
		t.Fatalf("no worker.spawned event names %s", spawned.ID)
	}
	for id, want := range created {
		row, err := c.Store.GetStep(id)
		if err != nil {
			t.Errorf("step %s has a worker.spawned event and no row: %v", id, err)
			continue
		}
		got := foldedStep{task: row.TaskID, title: row.Title, brief: row.Brief,
			kind: string(row.Kind)}
		if got != want {
			t.Errorf("step %s:\n table %+v\n fold  %+v", id, got, want)
		}
	}
	if ended[stranded.ID] != store.StepFailed || ended[dismissed.ID] != store.StepDone {
		t.Errorf("the events end the stranded step %q and the dismissed one %q",
			ended[stranded.ID], ended[dismissed.ID])
	}
	for id, want := range ended {
		row, err := c.Store.GetStep(id)
		if err != nil {
			t.Errorf("step %s has an ending event and no row: %v", id, err)
			continue
		}
		if row.Status != want {
			t.Errorf("step %s is %s in the table and %s by its last ending event",
				id, row.Status, want)
		}
	}
}
