package store

import "strings"

var IANAZone = map[string]string{
	"EST": "America/New_York", "EDT": "America/New_York",
	"CST": "America/Chicago", "CDT": "America/Chicago",
	"MST": "America/Denver", "MDT": "America/Denver",
	"PST": "America/Los_Angeles", "PDT": "America/Los_Angeles",
}

func ZoneFor(timezone string) (string, bool) {
	zone, found := IANAZone[strings.ToUpper(strings.TrimSpace(timezone))]
	return zone, found
}
