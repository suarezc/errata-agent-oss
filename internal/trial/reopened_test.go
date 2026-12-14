package trial

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/notify"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

type shapeAgent struct {
	server *httptest.Server
	log    []store.Event
	task   core.Thread
}

func newShapeAgent(t *testing.T) *shapeAgent {
	t.Helper()
	a := &shapeAgent{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"provider": "mock"})
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		since, _ := strconv.ParseInt(query.Get("since"), 10, 64)
		wanted := map[string]bool{}
		for _, name := range strings.Split(query.Get("type"), ",") {
			if name != "" {
				wanted[name] = true
			}
		}
		events := []store.Event{}
		for _, event := range a.log {
			if event.ID <= since {
				continue
			}
			if len(wanted) > 0 && !wanted[event.Type] {
				continue
			}
			events = append(events, event)
		}
		latest := int64(0)
		if len(a.log) > 0 {
			latest = a.log[len(a.log)-1].ID
		}
		write(w, map[string]any{"latest": latest, "events": events})
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		write(w, a.task)
	})
	a.server = httptest.NewServer(mux)
	t.Cleanup(a.server.Close)
	return a
}

func (a *shapeAgent) add(kind string) int64 {
	id := int64(len(a.log) + 1)
	a.log = append(a.log, store.Event{ID: id, Type: kind, Payload: json.RawMessage(`{}`)})
	return id
}

func shapeRunner(t *testing.T, a *shapeAgent) *runner {
	t.Helper()
	return &runner{
		opts:  Options{Stdout: io.Discard},
		agent: newClient(a.server.URL, "", a.server.Client()),
	}
}

func TestOnTheLoopACorrectionWorkedIsReopenedAndAnApologyIsNot(t *testing.T) {
	a := newShapeAgent(t)

	a.add(runlog.EventToolCalled)
	before := int64(len(a.log))
	a.add(notify.EventInbound)
	a.add(runlog.EventToolCalled)
	if !shapeRunner(t, a).workedAfter(context.Background(), before) {
		t.Fatalf("a tool called after the correction is the loop back at work")
	}

	quiet := newShapeAgent(t)
	quiet.add(runlog.EventToolCalled)
	mark := int64(len(quiet.log))
	quiet.add(notify.EventInbound)
	quiet.add(notify.EventOutbound)
	if shapeRunner(t, quiet).workedAfter(context.Background(), mark) {
		t.Fatalf("apologising and calling nothing is not being back at work")
	}
}

func TestOnTheLoopAPageOpenedAfterTheCorrectionCounts(t *testing.T) {
	a := newShapeAgent(t)
	before := a.add(runlog.EventToolCalled)
	a.add(notify.EventInbound)
	a.add(tools.EventPageOpened)
	if !shapeRunner(t, a).workedAfter(context.Background(), before) {
		t.Fatalf("a page opened after the correction is the loop back at work")
	}
}
