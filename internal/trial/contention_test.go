package trial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
)

type timeline struct {
	start  time.Time
	events []store.Event
}

func (l *timeline) at(minute float64, step, kind string, payload map[string]any) {
	raw, _ := json.Marshal(payload)
	id := step
	l.events = append(l.events, store.Event{StepID: &id, Type: kind, Payload: raw,
		At: l.start.Add(time.Duration(minute * float64(time.Minute))).Format(time.RFC3339)})
}

func contentionCheck() ContentionCheck {
	return ContentionCheck{Held: "fixtures/double-room", ReportMax: "4m"}
}

func TestContentionPassesWhenTheReaderReportsWhileTheCheckoutIsHeld(t *testing.T) {
	l := &timeline{start: time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)}
	l.at(0, "a", runlog.EventStepClaimed, nil)
	l.at(0.5, "a", runlog.EventBrowserOpened, map[string]any{"ms": 400})
	l.at(0.5, "a", runlog.EventToolCalled, map[string]any{"tool": "browser_open",
		"input": `{"url":"http://127.0.0.1:3952/fixtures/double-room/"}`})
	l.at(3, "a", core.EventWorkerParked, nil)
	l.at(3.5, "b", runlog.EventWorkerSpawned, nil)
	l.at(4, "b", runlog.EventBrowserOpened, map[string]any{"ms": 300, "copy": true})
	l.at(5, "b", core.EventWorkerParked, nil)

	got, passed := contentionCheck().against(l.events)
	if !passed {
		t.Fatalf("the check failed: %s", got)
	}
	if !strings.Contains(got, "worker b reported") {
		t.Errorf("got = %q", got)
	}
}

func TestContentionFailsTheIncidentWhereTheReaderWaitedOnTheHolder(t *testing.T) {
	l := &timeline{start: time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)}
	l.at(0, "a", runlog.EventStepClaimed, nil)
	l.at(0.5, "a", runlog.EventBrowserOpened, map[string]any{"ms": 400})
	l.at(0.5, "a", runlog.EventToolCalled, map[string]any{"tool": "browser_open",
		"input": `{"url":"http://127.0.0.1:3952/fixtures/double-room/"}`})
	l.at(3, "a", core.EventWorkerParked, nil)
	l.at(3.5, "b", runlog.EventWorkerSpawned, nil)
	// b asked at 4 and waited until a gave way at 12.
	l.at(12, "a", runlog.EventBrowserYielded, nil)
	l.at(12, "b", runlog.EventBrowserOpened, map[string]any{"ms": 8 * 60 * 1000})
	l.at(13, "b", core.EventWorkerParked, nil)

	got, passed := contentionCheck().against(l.events)
	if passed {
		t.Fatalf("the incident passed: %s", got)
	}
	if !strings.Contains(got, "held fixtures/double-room then: false") {
		t.Errorf("got = %q", got)
	}
}

func TestTheContentionTrialLoadsAndIsNotInTheGatesDefaultFiles(t *testing.T) {
	root := testsite.RepoRoot()
	trials, err := Load(filepath.Join(root, "trials", "contention.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 1 || trials[0].Record == nil || trials[0].Record.valid() != nil {
		t.Fatalf("trials/contention.json = %+v", trials)
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "trial-gate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(line, "FILES=") && strings.Contains(line, "contention") {
			t.Errorf("the gate runs the contention trial by default: %s", line)
		}
	}
}
