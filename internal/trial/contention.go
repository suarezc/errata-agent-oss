package trial

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/core"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
)

// ContentionCheck passes when a worker opened a browser while another worker
// held one on the page Held, the reader's first report came within ReportMax
// of its spawn, and the holder still held its browser when that report came.
type ContentionCheck struct {
	Held string `json:"held"`

	ReportMax string `json:"reportMax"`
}

func (c ContentionCheck) want() string {
	return fmt.Sprintf("a second worker reported within %s while another held %s",
		c.ReportMax, c.Held)
}

type hold struct {
	step     string
	from, to time.Time
}

func (h hold) during(at time.Time) bool {
	return !at.Before(h.from) && (h.to.IsZero() || at.Before(h.to))
}

func (c ContentionCheck) against(events []store.Event) (string, bool) {
	limit, err := time.ParseDuration(c.ReportMax)
	if err != nil {
		return fmt.Sprintf("%q is not a duration", c.ReportMax), false
	}
	holds := map[string]*hold{}
	onHeld := map[string]bool{}
	spawned := map[string]time.Time{}
	reported := map[string]time.Time{}
	type open struct {
		step string
		at   time.Time
	}
	opens := []open{}
	for _, event := range events {
		step := ""
		if event.StepID != nil {
			step = *event.StepID
		}
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
		if err != nil || step == "" {
			continue
		}
		switch event.Type {
		case runlog.EventStepClaimed, runlog.EventWorkerSpawned:
			if _, seen := spawned[step]; !seen {
				spawned[step] = at
			}
		case core.EventWorkerParked:
			if _, seen := reported[step]; !seen {
				reported[step] = at
			}
		case runlog.EventToolCalled:
			var payload struct {
				Input string `json:"input"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			if strings.Contains(payload.Input, c.Held) {
				onHeld[step] = true
			}
		case runlog.EventBrowserNone:
			// An open is recorded when it returns; it asked that long before.
			var payload struct {
				WaitedMs int64 `json:"waitedMs"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			opens = append(opens, open{step: step,
				at: at.Add(-time.Duration(payload.WaitedMs) * time.Millisecond)})
		case runlog.EventBrowserOpened, runlog.EventBrowserReattached:
			var payload struct {
				Ms int64 `json:"ms"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			opens = append(opens, open{step: step,
				at: at.Add(-time.Duration(payload.Ms) * time.Millisecond)})
			if held, open := holds[step]; !open || !held.to.IsZero() {
				holds[step] = &hold{step: step, from: at}
			}
		case runlog.EventBrowserClosed, runlog.EventBrowserYielded, runlog.EventBrowserWarmed:
			if held, open := holds[step]; open && held.to.IsZero() {
				held.to = at
			}
		}
	}
	closest := "no worker held " + c.Held + " while another opened a browser"
	for holder := range onHeld {
		held, ok := holds[holder]
		if !ok {
			continue
		}
		for _, opened := range opens {
			if opened.step == holder || !held.during(opened.at) {
				continue
			}
			from, spawnedOK := spawned[opened.step]
			report, reportedOK := reported[opened.step]
			if !spawnedOK || !reportedOK {
				closest = fmt.Sprintf("worker %s opened a browser while %s held %s, "+
					"and never reported", opened.step, holder, c.Held)
				continue
			}
			took := report.Sub(from)
			still := held.during(report)
			got := fmt.Sprintf("worker %s reported %s after it was spawned; %s held %s then: %t",
				opened.step, wall(took), holder, c.Held, still)
			if took <= limit && still {
				return got, true
			}
			closest = got
		}
	}
	return closest, false
}
