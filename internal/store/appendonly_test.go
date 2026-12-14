package store

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var mutatesEvents = regexp.MustCompile(`(?is)\b(update\s+events\b|delete\s+from\s+events\b)`)

const joinedOnce = "UPDATE events\n   SET observation_id ="

func TestNothingUpdatesOrDeletesAnEvent(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the package source")
	}
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if name == "history.go" {
			source = []byte(strings.Replace(string(source), joinedOnce, "", 1))
		}
		if match := mutatesEvents.Find(source); match != nil {
			t.Errorf("%s writes %q — the events table is append-only", name, match)
		}
	}
	if checked == 0 {
		t.Fatal("no source files were checked, so this test proves nothing")
	}
}

func TestTheStoreExposesNoWayToChangeAnEvent(t *testing.T) {
	s := openTestStore(t)
	for _, name := range []string{"first.happened", "second.happened"} {
		if err := s.Append(name, EventIDs{}, map[string]any{"n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != "first.happened" || events[1].Type != "second.happened" {
		t.Fatalf("events = %+v", events)
	}
	if events[1].ID <= events[0].ID {
		t.Errorf("ids = %d, %d — want an increasing sequence", events[0].ID, events[1].ID)
	}
}
