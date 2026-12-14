package trial

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMovingAConditionToTodayAndBackLosesNothing(t *testing.T) {
	zone, _ := time.LoadLocation(BaseTimezone)
	files, _ := filepath.Glob("../../trials/*.json")
	for _, file := range files {
		if filepath.Base(file) == "gate.json" {
			continue
		}
		trials, err := Load(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range trials {
			if one.Now == "" {
				continue
			}
			at, _ := time.Parse(time.RFC3339, one.Now)
			ahead, err := Today([]Trial{one}, at.AddDate(0, 0, 40), zone)
			if err != nil {
				t.Fatal(err)
			}
			back, err := Today(ahead, at, zone)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back[0], one) {
				t.Errorf("%s/%s changed on the way there and back:\n%+v\n%+v",
					file, one.Name, one, back[0])
			}
		}
	}
}

func TestAMorningStaysAMorningAcrossTheClockChange(t *testing.T) {
	zone, _ := time.LoadLocation(BaseTimezone)
	var asked Trial
	if err := json.Unmarshal([]byte(`{"name":"twice-tomorrow","goal":"remind me at 8",
		"now":"2026-09-10T14:00:00Z",
		"record":{"checks":[{"name":"both","moments":["2026-09-11T12:00:00Z"]}]}}`), &asked); err != nil {
		t.Fatal(err)
	}
	today := time.Date(2026, time.November, 12, 9, 0, 0, 0, zone)
	moved, err := Today([]Trial{asked}, today, zone)
	if err != nil {
		t.Fatal(err)
	}
	if moved[0].Now != "2026-11-12T15:00:00Z" {
		t.Errorf("now = %s, want 10 AM on Nov 12 in New York", moved[0].Now)
	}
	if got := moved[0].Record.Checks[0].Moments.Sets[0][0]; got != "2026-11-13T13:00:00Z" {
		t.Errorf("the 8 AM moment = %s, want 8 AM on Nov 13 in New York", got)
	}

	asked.KeepDate = true
	kept, _ := Today([]Trial{asked}, today, zone)
	if kept[0].Now != asked.Now {
		t.Errorf("a condition that keeps its date moved to %s", kept[0].Now)
	}
}
