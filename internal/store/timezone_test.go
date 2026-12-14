package store

import (
	"strings"
	"testing"
	"time"
)

func TestZoneForIsTheEightAbbreviationsAndNothingElse(t *testing.T) {
	for abbreviation, want := range map[string]string{
		"EST": "America/New_York", "edt": "America/New_York",
		"CST": "America/Chicago", "CDT": "America/Chicago",
		"MST": "America/Denver", "MDT": "America/Denver",
		"PST": "America/Los_Angeles", " PDT ": "America/Los_Angeles",
	} {
		zone, found := ZoneFor(abbreviation)
		if !found || zone != want {
			t.Errorf("ZoneFor(%q) = %q, %v", abbreviation, zone, found)
		}
		if _, err := time.LoadLocation(zone); err != nil {
			t.Errorf("%s maps to %q, which this machine cannot load: %v", abbreviation, zone, err)
		}
	}
	for _, name := range []string{"America/New_York", "UTC", "", "Mars/Olympus"} {
		if zone, found := ZoneFor(name); found {
			t.Errorf("ZoneFor(%q) = %q — it is not an abbreviation", name, zone)
		}
	}

	fixed, err := time.LoadLocation("EST")
	if err != nil {
		t.Skipf("this machine has no EST zone to compare against: %v", err)
	}
	if zone, _ := time.Date(2026, 9, 4, 8, 58, 0, 0, time.UTC).In(fixed).Zone(); !strings.EqualFold(zone, "EST") {
		t.Errorf("EST in September is %q — the defect this migration is about is gone", zone)
	}
}
