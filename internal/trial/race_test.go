package trial

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
)

type racer struct {
	server *httptest.Server

	mu sync.Mutex

	said []string

	running bool
	raced   chan struct{}

	last string

	tasks []store.Task
	log   []store.Event
}

func newRacer(t *testing.T) *racer {
	t.Helper()
	a := &racer{raced: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{
			"provider": "codex-oauth", "label": "codex-oauth", "signedIn": true,
			"settings": map[string]any{"model": "gpt-5.6-sol", "effort": "high"},
		})
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		wanted := map[string]bool{}
		for _, name := range strings.Split(r.URL.Query().Get("type"), ",") {
			if name != "" {
				wanted[name] = true
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		events := []store.Event{}
		for _, event := range a.log {
			if len(wanted) == 0 || wanted[event.Type] {
				events = append(events, event)
			}
		}
		write(w, map[string]any{"latest": int64(len(a.log)), "events": events})
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		text := str(body["text"])
		a.mu.Lock()
		a.said = append(a.said, text)
		a.last = text
		held := a.running
		if !held {
			a.running = true
		} else {

			a.append(core.EventLoopQueued, map[string]any{"chars": len(text)})
		}
		a.mu.Unlock()
		if held {
			close(a.raced)
			write(w, map[string]any{"kind": "reply", "kinds": []string{"reply"}})
			return
		}

		select {
		case <-a.raced:
		case <-time.After(2 * time.Second):
		}
		a.mu.Lock()
		a.tasks = append([]store.Task{{ID: "t291", Goal: a.last,
			Status: store.TaskClosed, CreatedAt: "2026-09-16T18:40:04Z"}}, a.tasks...)
		a.append(core.EventTaskCreated, map[string]any{"goal": a.last, "on": "call"})
		a.running = false
		a.mu.Unlock()
		write(w, map[string]any{"kind": "reply", "kinds": []string{"reply"}, "taskId": "t291"})
	})
	mux.HandleFunc("GET /tasks", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		write(w, a.tasks)
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if len(a.tasks) == 0 {
			http.Error(w, "no such task", http.StatusNotFound)
			return
		}
		write(w, core.Thread{
			Task: a.tasks[0],
			Steps: []store.Step{{ID: "s1", TaskID: "t291", Kind: "worker",
				Title:  "Indian places near the Pekin house",
				Brief:  "find good indian near pekin",
				Status: store.StepDone}},
			Artifacts: []store.Artifact{{ID: "a1", Kind: store.KindAnswer,
				Title: "Actively searching now",
				Body: "Actively searching now. The dinner-research worker is " +
					"running; no results have been reported yet."}},
			Events: []store.Event{
				{ID: 1, Type: "task.created",
					At: "2026-09-16T18:40:04Z", Payload: json.RawMessage(`{}`)},

				{ID: 2, Type: notify.EventOutbound,
					At: "2026-09-16T18:52:00Z", Payload: json.RawMessage(
						`{"kind":"message","taskId":"t291","part":1,"parts":1,` +
							`"text":"Actively searching now. The dinner-research worker ` +
							`is running; no results have been reported yet."}`)},
			},
		})
	})
	mux.HandleFunc("GET /tasks/{id}/usage", func(w http.ResponseWriter, r *http.Request) {
		write(w, core.Usage{Steps: []core.StepUsage{}})
	})
	mux.HandleFunc("GET /metrics.json", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"tasks": []any{}})
	})
	a.server = httptest.NewServer(mux)
	t.Cleanup(a.server.Close)
	return a
}

func (a *racer) append(eventType string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	a.log = append(a.log, store.Event{ID: int64(len(a.log) + 1),
		Type: eventType, Payload: body})
}

func TestAMidTurnConditionGoesThroughTheOwnersDoor(t *testing.T) {
	agent := newRacer(t)
	out := t.TempDir()
	condition := Trial{
		Name:    "a-status-ask-races-the-work",
		Goal:    "Good indian near the pekin place? Also good spots in general",
		MidTurn: "Status?",
		Record: &RecordCheck{Checks: []RoadCheck{
			{Name: "the mid-turn word did not become the work's name", GoalNever: "Status?"},
			{Name: "nothing ended on a report of itself",
				AnswerNever: "no results have been reported"},
		}},
	}
	records, err := Run(context.Background(), Options{
		Server: agent.server.URL, Out: out, Stdout: io.Discard,
		Poll: 10 * time.Millisecond, MidTurnAfter: 20 * time.Millisecond,
	}, []Trial{condition})
	if err != nil {
		t.Fatal(err)
	}
	record := records[0]
	if record.TaskID != "t291" {
		t.Fatalf("the span was not found: taskId = %q", record.TaskID)
	}
	if len(agent.said) != 2 || agent.said[0] != condition.Goal || agent.said[1] != "Status?" {
		t.Fatalf("what was said through the door: %q", agent.said)
	}

	if record.Race == nil || !record.Race.Took() {
		t.Fatalf("the race is not on the record: %+v", record.Race)
	}
	if !record.Race.Queued || !record.Race.Ahead {
		t.Errorf("the race reading: %+v", record.Race)
	}
	if record.Road == nil || record.Road.Total != 2 {
		t.Fatalf("the checks were not read: %+v", record.Road)
	}

	for _, check := range record.Road.Checks {
		if check.Passed {
			t.Errorf("%s passed on the run it was written against: %+v", check.Name, check)
		}
	}
	if got := record.Road.Checks[0].Got; !strings.Contains(got, "t291") {
		t.Errorf("the goal-steal check does not name the span: %q", got)
	}

	if len(record.Tasks) != 1 || record.Tasks[0].Goal != "Status?" {
		t.Errorf("the spans read back: %+v", record.Tasks)
	}
}

func TestARaceThatDidNotTakeIsNotReadAsAReading(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "the mid-turn word did not become the work's name", GoalNever: "Status?"},
	}}
	reading := check.Road(Ran{
		Tasks: []Landed{{ID: "t1", Goal: "Good indian near the pekin place",
			Status: string(store.TaskClosed), Answer: "Three places."}},
		Took: time.Minute})
	if !reading.Checks[0].Passed {
		t.Errorf("a span opened under the goal failed the goal-steal check: %+v",
			reading.Checks[0])
	}
	if got := reading.Checks[0].Got; got != "no span was opened under it" {
		t.Errorf("got = %q", got)
	}
}

func TestActedIsTheFloorUnderTheWork(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "the restaurant work called instruments",
			Acted: &ActedCheck{On: "indian", Min: 1}},
	}}
	worker := func(title, brief string, calls int) store.Step {
		return store.Step{Kind: "worker", Title: title, Brief: brief,
			Usage: store.Usage{ToolCalls: calls}}
	}
	nothing := check.Road(Ran{Steps: []store.Step{
		worker("Pekin dinner research", "find good indian near pekin", 0)},
		Took: time.Minute})
	if nothing.Checks[0].Passed {
		t.Errorf("a step that called nothing passed the floor: %+v", nothing.Checks[0])
	}
	if want := nothing.Checks[0].Want; want != `the step for "indian" called >= 1 instruments` {
		t.Errorf("want = %q", want)
	}

	acted := check.Road(Ran{Steps: []store.Step{
		worker("Pekin dinner research", "find good indian near pekin", 6)},
		Took: time.Minute})
	if !acted.Checks[0].Passed {
		t.Errorf("a step that called six passed nothing: %+v", acted.Checks[0])
	}

	elsewhere := check.Road(Ran{Steps: []store.Step{
		worker("Write the answer", "say what was found", 4)}, Took: time.Minute})
	if elsewhere.Checks[0].Passed || elsewhere.Checks[0].Got != "no step was for it" {
		t.Errorf("%+v", elsewhere.Checks[0])
	}
}

func TestAMidTurnConditionCarriesNothingButWords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trials.json")
	wrote(t, path, `[{"name":"race","goal":"good indian near me","midTurn":"Status?",`+
		`"notBefore":"2026-09-16T18:40:00Z"}]`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "said through the owner's door") {
		t.Fatalf("err = %v", err)
	}
	wrote(t, path, `[{"name":"race","goal":"good indian near me","midTurn":"Status?"}]`)
	trials, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if trials[0].MidTurn != "Status?" {
		t.Errorf("midTurn = %q", trials[0].MidTurn)
	}
}

func TestTheRaceConditionLoads(t *testing.T) {
	trials, err := Load(filepath.Join(testsite.RepoRoot(), RaceFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 1 {
		t.Fatalf("%s holds %d conditions, want 1", RaceFile, len(trials))
	}
	condition := trials[0]
	if condition.MidTurn == "" || condition.Then == "" || condition.Now == "" {
		t.Errorf("%s says less than it has to: %+v", condition.Name, condition)
	}
	if condition.Record == nil || len(condition.Record.Checks) != 3 {
		t.Fatalf("%s holds %+v", condition.Name, condition.Record)
	}
}
