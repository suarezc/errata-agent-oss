package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/desk"
	"errata-agent/internal/store"
)

// landsFile writes raw at path in a fresh desk and lands the desk as today's pass.
func landsFile(t *testing.T, c *Core, path, raw string) {
	t.Helper()
	d := atDesk(t, c)
	if err := d.Put(desk.TreeDir+"/"+path, raw); err != nil {
		t.Fatal(err)
	}
	date := today(c)
	c.landDesk(d, occasion{kind: store.KindDay, title: date, date: date}, nil)
}

func TestAStatusFlipsBothWaysOnWhatTheRecordShows(t *testing.T) {
	c := loop(t)
	trip := theTrip(t, c)
	if trip.Status != store.StatusActive || trip.Kind != store.KindWorkstream {
		t.Fatalf("a new subject = %+v", trip)
	}

	path, raw := documentFile(t, c, trip.ID, func(d *store.StandingDocument) {
		d.Status, d.Type = store.StatusCompleted, "trip"
	})
	landsFile(t, c, path, raw)
	done, err := c.Store.GetStandingDocument(trip.ID)
	if err != nil || !done.Completed() || done.Notes != "Nothing booked yet." ||
		done.Type != "trip" {
		t.Fatalf("after the trip ended = %+v (%v)", done, err)
	}
	raw = memoryText(t, c, path)
	if !strings.Contains(raw, "status: completed") || !strings.Contains(raw, "type: trip") {
		t.Fatalf("the file at %s = %s", path, raw)
	}

	_, raw = documentFile(t, c, trip.ID, func(d *store.StandingDocument) {
		d.Status, d.Notes = store.StatusActive, "The trip is back on for March."
	})
	landsFile(t, c, path, raw)
	back, err := c.Store.GetStandingDocument(trip.ID)
	if err != nil || back.Completed() || back.Notes != "The trip is back on for March." {
		t.Fatalf("after a day named it again = %+v (%v)", back, err)
	}
	if c.Store.StandingPath(trip.ID) != path {
		t.Errorf("a status flip moved the file from %s to %s", path,
			c.Store.StandingPath(trip.ID))
	}

	updated, err := c.Store.EventsOfType(EventStandingUpdated, 10)
	if err != nil || len(updated) != 2 {
		t.Fatalf("updated events = %d (%v)", len(updated), err)
	}
	if !strings.Contains(string(updated[0].Payload), `"status":"active"`) ||
		!strings.Contains(string(updated[1].Payload), `"status":"completed"`) ||
		!strings.Contains(string(updated[1].Payload), `"type":"trip"`) {
		t.Errorf("the flips are not on the record: %s / %s", updated[1].Payload,
			updated[0].Payload)
	}

	landsFile(t, c, path, memoryText(t, c, path))
	if still, _ := c.Store.GetStandingDocument(trip.ID); still.Completed() ||
		still.Version != back.Version {
		t.Errorf("a file left as it was moved the subject: %+v", still)
	}
}

func TestARemovedFileGoesWholeOntoTheRecord(t *testing.T) {
	c := loop(t)
	writtenDown(t, c, "Black coffee, no sugar.")
	spoke(t, c, "I take it black")
	before := memoryText(t, c, "knowledge/preferences/"+seededFile+".md")
	moved := "Inferred from how [[user]] orders.\n\nBlack coffee, no sugar."
	d := atDesk(t, c)
	ran(t, d, "git rm -q knowledge/preferences/"+seededFile+".md")
	if err := d.Put(desk.TreeDir+"/"+store.PreferencesDir+"/"+
		store.PreferencePath("food-and-drink"), store.RenderPreferenceFile(
		store.PreferenceFile{ID: "food-and-drink", Text: moved})); err != nil {
		t.Fatal(err)
	}
	date := today(c)
	c.landDesk(d, occasion{kind: store.KindDay, title: date, date: date}, nil)

	files, err := c.Store.PreferenceFiles()
	if err != nil || len(files) != 1 || files[0].ID != "food-and-drink" ||
		files[0].Text != moved {
		t.Fatalf("files = %+v (%v)", files, err)
	}
	removed, err := c.Store.EventsOfType(EventPreferenceRemoved, 10)
	if err != nil || len(removed) != 1 {
		t.Fatalf("removed events = %d (%v)", len(removed), err)
	}
	var payload struct {
		ID   string `json:"id"`
		Path string `json:"path"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(removed[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ID != seededFile || payload.Text != before ||
		payload.Path != "knowledge/preferences/"+seededFile+".md" {
		t.Errorf("the removal event = %+v, want the whole file", payload)
	}
}

func memoryText(t *testing.T, c *Core, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.Store.DataDir(), store.MemoryDir,
		filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
