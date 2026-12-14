package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const hostedBrief = "what does a Conrad suite go for"

func hostedStep(t *testing.T) *scripted {
	t.Helper()
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price the suite", Brief: hostedBrief,
	}, model.MockRule{
		When: hostedBrief, Unless: `name="search_record"`,
		Searches: []model.Search{
			{Query: "conrad suite rate", Cited: []model.Citation{
				{URL: "https://conrad.example/suites", Title: "Suites"},
				{URL: "https://booking.example/conrad", Title: "Rates"}}},
			{Query: "conrad suite december"},
		},
		Call: model.Calls(schema.SearchRecord, `{"query":"suite","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}, model.MockRule{
		When:  `name="search_record"`,
		Reply: "Priced it.",
	})
	s.runner.Models.MockHostedSearch = true
	return s
}

func calledTools(t *testing.T, s *scripted) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, event := range eventsOfType(t, s.store, EventToolCalled) {
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func TestTheRecordSaysWhatAHostedSearchSearchedForAndWhenItHappened(t *testing.T) {
	s := hostedStep(t)
	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}

	called := calledTools(t, s)
	if len(called) != 3 {
		t.Fatalf("tool.called = %+v, want the two searches and `search_record`", called)
	}

	for i, want := range []struct{ tool, via, query string }{
		{schema.Web, tools.WebHosted, "conrad suite rate"},
		{schema.Web, tools.WebHosted, "conrad suite december"},
		{schema.SearchRecord, "", "suite"},
	} {
		got := called[i]
		if got["tool"] != want.tool {
			t.Errorf("event %d is %v, want %s", i, got["tool"], want.tool)
		}
		if via, _ := got["via"].(string); via != want.via {
			t.Errorf("event %d via = %q, want %q", i, via, want.via)
		}
		if input, _ := got["input"].(string); !strings.Contains(input, want.query) {
			t.Errorf("event %d input = %q, want the query %q", i, input, want.query)
		}
	}

	sources, _ := called[0]["sources"].([]any)
	if len(sources) != 2 || sources[0] != "https://conrad.example/suites" ||
		sources[1] != "https://booking.example/conrad" {
		t.Errorf("sources = %v", called[0]["sources"])
	}
	if _, cited := called[1]["sources"]; cited {
		t.Errorf("the second search was given the first one's citations: %v", called[1])
	}

	turns, err := turnlog.Read(s.store.DataDir(), turnlog.StepPath(s.task.ID, s.step.ID))
	if err != nil {
		t.Fatal(err)
	}
	logged := []string{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindTool && turn.ToolName == schema.Web {
			logged = append(logged, turn.ToolInput)
		}
	}
	if len(logged) != 2 || !strings.Contains(logged[0], "conrad suite rate") {
		t.Errorf("the turn log holds %v", logged)
	}
}

type stubSearch string

func (s stubSearch) Search(context.Context, string) (string, error) { return string(s), nil }

func (stubSearch) Name() string { return "stub" }

func TestAnIndexSearchIsRecordedUnderTheIndexsName(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price the suite", Brief: hostedBrief,
	}, model.MockRule{
		When: hostedBrief, Unless: `name="web"`,
		Call: model.Calls("web", `{"query":"conrad suite rate"}`),
	}, model.MockRule{
		When:  `name="web"`,
		Reply: "Priced it.",
	})
	s.runner.Web = stubSearch("one result")

	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}
	called := calledTools(t, s)
	if len(called) != 1 || called[0]["tool"] != schema.Web {
		t.Fatalf("tool.called = %+v", called)
	}
	if via, _ := called[0]["via"].(string); via != "stub" {
		t.Errorf("an index search was recorded via %q: %v", via, called[0])
	}
}

func TestTheRecordHoldsWhatAHostedSearchRead(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price the suite", Brief: hostedBrief,
	}, model.MockRule{
		When: hostedBrief, Unless: `name="search_record"`,
		Searches: []model.Search{{
			Action: "search", Query: "conrad suite rate",
			Retrieved: []string{"https://conrad.example/suites", "https://hotels.example/conrad"},
			Results: []model.SearchResult{
				{Title: "Suites", URL: "https://conrad.example/suites",
					Snippet: "The suite is £420 a night."},
				{Title: "Conrad", URL: "https://hotels.example/conrad", Snippet: "From £399."},
			},
			Cited: []model.Citation{{URL: "https://conrad.example/suites", Title: "Suites"}},
		}, {
			Action: "open_page", URL: "https://conrad.example/suites",
		}},
		Call: model.Calls(schema.SearchRecord, `{"query":"suite","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}, model.MockRule{
		When:  `name="search_record"`,
		Reply: "Priced it.",
	})
	s.runner.Models.MockHostedSearch = true
	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}

	called := calledTools(t, s)
	if len(called) != 3 {
		t.Fatalf("tool.called = %+v, want both actions and `search`", called)
	}
	read, _ := called[0]["retrieved"].([]any)
	if len(read) != 2 || read[1] != "https://hotels.example/conrad" {
		t.Errorf("retrieved = %v, want every page the search read", called[0]["retrieved"])
	}
	if count, _ := called[0]["results"].(float64); int(count) != 2 {
		t.Errorf("results = %v, want two", called[0]["results"])
	}

	if input, _ := called[1]["input"].(string); !strings.Contains(input, "open_page") ||
		!strings.Contains(input, "https://conrad.example/suites") {
		t.Errorf("the opened page is on the record as %q", called[1]["input"])
	}

	turns, err := turnlog.Read(s.store.DataDir(), turnlog.StepPath(s.task.ID, s.step.ID))
	if err != nil {
		t.Fatal(err)
	}
	output := ""
	for _, turn := range turns {
		if turn.Kind == turnlog.KindTool && turn.ToolName == schema.Web && output == "" {
			output = turn.ToolOutput
		}
	}
	for _, want := range []string{
		"The suite is £420 a night.", "From £399.", "Suites",
		"read: https://conrad.example/suites https://hotels.example/conrad",
		"cited: https://conrad.example/suites",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("the turn log does not hold %q; it holds %q", want, output)
		}
	}
}

func TestTheRecordTimesTheRequestAndEachHostedSearchInIt(t *testing.T) {
	started := time.Date(2026, 9, 26, 17, 13, 5, 120_000_000, time.UTC)
	done := started.Add(2*time.Second + 340*time.Millisecond)
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price the suite", Brief: hostedBrief,
	}, model.MockRule{
		When: hostedBrief, Unless: `name="search_record"`,
		Searches: []model.Search{
			{ID: "ws_1", Query: "conrad suite rate", StartedAt: started, DoneAt: done},
		},
		Call: model.Calls(schema.SearchRecord, `{"query":"suite","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}, model.MockRule{
		When:  `name="search_record"`,
		Reply: "Priced it.",
	})
	s.runner.Models.MockHostedSearch = true
	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}

	called := calledTools(t, s)
	if len(called) == 0 || called[0]["via"] != tools.WebHosted {
		t.Fatalf("tool.called = %+v, want the hosted search first", called)
	}
	if called[0]["startedAt"] != "2026-09-26T17:13:05.120Z" || called[0]["doneAt"] != "2026-09-26T17:13:07.460Z" {
		t.Errorf("the search event is timed %v to %v", called[0]["startedAt"], called[0]["doneAt"])
	}

	requests := eventsOfType(t, s.store, EventRequestCompleted)
	if len(requests) == 0 {
		t.Fatal("no request.completed on the record")
	}
	for _, event := range requests {
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		sent, _ := payload["sentAt"].(string)
		finished, _ := payload["doneAt"].(string)
		if sent == "" || finished == "" || finished < sent {
			t.Errorf("request.completed is timed %q to %q: %s", sent, finished, event.Payload)
		}
	}

	turns, err := turnlog.Read(s.store.DataDir(), turnlog.StepPath(s.task.ID, s.step.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		switch {
		case turn.Kind == turnlog.KindTool && turn.ToolName == schema.Web:
			if turn.StartedAt != "2026-09-26T17:13:05.120Z" || turn.DoneAt != "2026-09-26T17:13:07.460Z" {
				t.Errorf("the search turn is timed %s to %s", turn.StartedAt, turn.DoneAt)
			}
			if turn.DurationMs != 0 {
				t.Errorf("the search turn counts %d ms that the model turn already counts", turn.DurationMs)
			}
		case turn.Kind == turnlog.KindModel:
			if turn.SentAt == "" || turn.DoneAt == "" {
				t.Errorf("model turn %d is not timed: sent %q done %q", turn.N, turn.SentAt, turn.DoneAt)
			}
		}
	}
}

func TestATimedToolCallIsOnTheRecordWithItsStartAndEnd(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price the suite", Brief: hostedBrief,
	}, model.MockRule{Reply: "unused"})
	caller := &Caller{Store: s.store, LogPath: turnlog.StepPath(s.task.ID, s.step.ID)}
	ids := store.EventIDs{TaskID: s.task.ID, StepID: s.step.ID}

	caller.ToolVia(ids, schema.Web, `{"query":"conrad"}`, "one result", 1500*time.Millisecond, "brave")
	caller.Tool(ids, schema.SearchRecord, `{"query":"suite"}`, "nothing", 0)

	called := calledTools(t, s)
	if len(called) != 2 {
		t.Fatalf("tool.called = %+v, want two", called)
	}
	startedAt, _ := called[0]["startedAt"].(string)
	doneAt, _ := called[0]["doneAt"].(string)
	started, err1 := time.Parse(time.RFC3339Nano, startedAt)
	done, err2 := time.Parse(time.RFC3339Nano, doneAt)
	if err1 != nil || err2 != nil || done.Sub(started) != 1500*time.Millisecond {
		t.Errorf("the timed call is on the record from %q to %q", startedAt, doneAt)
	}
	if _, timed := called[1]["startedAt"]; timed {
		t.Errorf("an untimed call carries a start: %v", called[1])
	}
}
