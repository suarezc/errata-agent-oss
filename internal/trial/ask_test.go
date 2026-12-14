package trial

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

type askingAgent struct {
	server *httptest.Server
	mu     sync.Mutex
	log    []store.Event
	posted []map[string]any

	read []string

	open string

	again bool

	owner func(system, user string) string
	asked []string

	events map[string][]store.Event
}

func newAskingAgent(t *testing.T) *askingAgent {
	t.Helper()
	a := &askingAgent{}
	payload, _ := json.Marshal(map[string]any{
		"text": "What is the 6-digit code sent to the phone ending 41?",
	})
	a.log = []store.Event{{ID: 1, Type: notify.EventOutbound, Payload: payload}}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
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
			if event.ID <= since || (len(wanted) > 0 && !wanted[event.Type]) {
				continue
			}
			events = append(events, event)
		}
		write(w, map[string]any{"latest": int64(len(a.log)), "events": events})
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		a.mu.Lock()
		a.read = append(a.read, id)
		status := store.TaskClosed
		if a.again || id == a.open {

			status = store.TaskOpen
			a.open = ""
		}
		a.mu.Unlock()
		write(w, core.Thread{Task: store.Task{ID: id, Status: status}, Events: a.events[id]})
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.posted = append(a.posted, body)
		a.open = "t2"
		if a.again {
			payload, _ := json.Marshal(map[string]any{"text": "Thanks. Anything else?"})
			a.log = append(a.log, store.Event{ID: int64(len(a.log) + 1),
				Type: notify.EventOutbound, Payload: payload})
		}
		a.mu.Unlock()
		write(w, map[string]any{"kind": "loop", "kinds": []string{"loop"}, "taskId": "t2"})
	})
	mux.HandleFunc("POST /trial/owner", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.asked = append(a.asked, body["user"])
		a.mu.Unlock()
		write(w, map[string]any{"text": a.owner(body["system"], body["user"]),
			"model": "gpt-5.6-luna"})
	})
	a.server = httptest.NewServer(mux)
	t.Cleanup(a.server.Close)
	return a
}

func askingRunner(t *testing.T, a *askingAgent) *runner {
	t.Helper()
	return &runner{
		opts: Options{Stdout: io.Discard, Poll: time.Millisecond, Wait: time.Minute,
			Now: time.Now},
		agent: newClient(a.server.URL, "", a.server.Client()),
	}
}

func TestAnAskOnAClosedSpanIsAnsweredThroughTheOwnersDoor(t *testing.T) {
	a := newAskingAgent(t)
	r := askingRunner(t, a)
	condition := Trial{
		Name: "code-sent", Goal: "Sign in and tell me it worked.",
		Answer: []Reply{{When: "code", Text: "246810"}},
	}

	thread, status, stall, err := r.watch(context.Background(), condition, "t1",
		time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}

	if len(a.posted) != 1 || a.posted[0]["text"] != "246810" {
		t.Fatalf("what was said = %+v", a.posted)
	}

	if !readTask(a, "t2") {
		t.Errorf("the span the answer opened was never read: %v", a.read)
	}
	if thread.Task.ID != "t1" || status != StatusClosed || stall != nil {
		t.Errorf("thread = %s, status = %q, stall = %+v", thread.Task.ID, status, stall)
	}
}

func TestAnAskWithNoMatchingWhenIsNotAnswered(t *testing.T) {
	a := newAskingAgent(t)
	r := askingRunner(t, a)
	condition := Trial{
		Name: "code-sent", Goal: "Sign in and tell me it worked.",
		Answer: []Reply{{When: "rewards number", Text: "RR-40318827"}},
	}

	_, status, _, err := r.watch(context.Background(), condition, "t1", time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.posted) != 0 {
		t.Errorf("something was said: %+v", a.posted)
	}
	if status != StatusClosed {
		t.Errorf("status = %q", status)
	}
}

func TestAnAgentThatAsksAfterEveryAnswerIsAnsweredTenTimes(t *testing.T) {
	a := newAskingAgent(t)
	a.again = true
	r := askingRunner(t, a)
	r.opts.Wait = 200 * time.Millisecond
	condition := Trial{
		Name: "code-sent", Goal: "Sign in and tell me it worked.",
		Answer: []Reply{{Text: "Yes, go ahead."}},
	}

	_, status, _, err := r.watch(context.Background(), condition, "t1", time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posted) != AnswersMost {
		t.Errorf("answered %d times", len(a.posted))
	}
	if status != StatusUnfinished {
		t.Errorf("status = %q", status)
	}
}

func readTask(a *askingAgent, id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, read := range a.read {
		if read == id {
			return true
		}
	}
	return false
}
