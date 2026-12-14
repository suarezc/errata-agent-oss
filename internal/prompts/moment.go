package prompts

import (
	"strings"
	"time"
)

const MomentFormat = "Monday, January 2, 2006, 3:04 PM MST (UTC-07:00)"

func InZone(at time.Time, timezone string) time.Time {
	zone := strings.TrimSpace(timezone)
	if zone == "" {
		return at
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return at
	}
	return at.In(location)
}
