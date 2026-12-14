package core

import (
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func TestATaskOfTheNewShapeCarriesThroughTheLoop(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the tasting menu", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(task.ID, "task-") {
		t.Fatalf("the task is %q", task.ID)
	}
	landed, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the menu", Brief: "read it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(landed.ID, store.StepDone,
		"Eight courses, £95, Thursdays only.", ""); err != nil {
		t.Fatal(err)
	}
	running, err := c.Store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Book it", Brief: "book it"})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(running.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if err := c.Store.Append(EventTaskAnswered, store.EventIDs{
		TaskID: task.ID, StepID: landed.ID}, map[string]any{"chars": 12}); err != nil {
		t.Fatal(err)
	}

	events, err := c.Store.EventsForTask(task.ID)
	if err != nil || len(events) == 0 {
		t.Fatalf("the task's events = %d (%v)", len(events), err)
	}
	if steps, err := c.Store.EventsForStep(landed.ID); err != nil || len(steps) != 1 {
		t.Fatalf("the step's events = %d (%v)", len(steps), err)
	}

	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "Book the tasting menu", Carrier: running.ID, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	rows := openEntries(t, c)
	if len(rows) != 1 || rows[0].Entry != entry.ID || rows[0].Holder != store.HolderYou ||
		rows[0].Task != task.ID || rows[0].Title != "Book the tasting menu" {
		t.Fatalf("the open list does not carry the entry: %+v", rows)
	}

	whole := wholeOf(t, tools.ReadRecord(c.Store, task.ID, nil))
	for _, want := range []string{
		`<task id="` + task.ID + `" status="open"`,
		`<step id="` + landed.ID + `" kind="worker" status="done">`,
		"<summary>Eight courses, £95, Thursdays only.</summary>",
		`<step id="` + running.ID + `" kind="worker" status="claimed">`,
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("the task read back does not carry %q:\n%s", want, whole)
		}
	}
}
