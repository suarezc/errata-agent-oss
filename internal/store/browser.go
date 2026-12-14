package store

import (
	"encoding/json"
	"time"
)

// Step meta a step's browser is listed by.
const (
	// MetaBrowserKind is the browser a step holds: writable or read_copy.
	MetaBrowserKind = "browserKind"

	BrowserWritable = "writable"

	BrowserReadCopy = "read_copy"

	// MetaBrowserWait is "waiting" while an open waits, and "none" once the
	// worker is parked because no browser came free.
	MetaBrowserWait = "browserWait"

	BrowserWaiting = "waiting"

	BrowserNone = "none"

	MetaBrowserWaitSince = "browserWaitSince"

	MetaBrowserHeldBy = "browserHeldBy"

	MetaBrowserMisses = "browserMisses"
)

// BrowserHeld is one browser another step held when a step waited for one.
type BrowserHeld struct {
	Step  string
	Kind  string
	Since time.Time
}

// BrowserWait is how a step stands on getting a browser.
type BrowserWait struct {
	Kind   string
	Wait   string
	Since  time.Time
	HeldBy []BrowserHeld
	Misses int
}

func BrowserOf(step Step) BrowserWait {
	out := BrowserWait{Misses: MetaInt(step.Meta[MetaBrowserMisses])}
	out.Kind, _ = step.Meta[MetaBrowserKind].(string)
	out.Wait, _ = step.Meta[MetaBrowserWait].(string)
	if raw, _ := step.Meta[MetaBrowserWaitSince].(string); raw != "" {
		out.Since, _ = time.Parse(time.RFC3339, raw)
	}
	held, _ := step.Meta[MetaBrowserHeldBy].([]any)
	for _, one := range held {
		fields, _ := one.(map[string]any)
		hold := BrowserHeld{}
		hold.Step, _ = fields["step"].(string)
		hold.Kind, _ = fields["kind"].(string)
		if raw, _ := fields["since"].(string); raw != "" {
			hold.Since, _ = time.Parse(time.RFC3339, raw)
		}
		if hold.Step != "" {
			out.HeldBy = append(out.HeldBy, hold)
		}
	}
	return out
}

func MetaInt(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		got, _ := n.Int64()
		return int(got)
	}
	return 0
}
