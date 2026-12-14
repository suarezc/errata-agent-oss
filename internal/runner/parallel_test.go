package runner

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestThreeLooksInOneTurnRunTogetherAndAnswerInOrder(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price three", Brief: threeBrief,
	},
		model.MockRule{
			When: threeBrief, Unless: "<call_output>", Times: 1,
			Call: model.Calls("web", `{"query":"one"}`),
			Also: []*model.MockCall{
				model.Calls("web", `{"query":"two"}`),
				model.Calls("web", `{"query":"three"}`),
			},
		},
		model.MockRule{
			When:  "<call_output>",
			Reply: "Priced.",
		},
	)
	s.runner.Web = answering{}

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	looks, worker := 0, 0
	for _, turn := range s.turns(t) {
		switch turn.Kind {
		case "tool":
			if turn.ToolName == "web" {
				looks++
			}
		case "model":
			if turn.Seat == "worker" {
				worker++
			}
		}
	}
	if looks != 3 {
		t.Fatalf("web calls = %d, want the three the turn asked for", looks)
	}
	if worker != 2 {
		t.Errorf("worker turns = %d, want the turn that asked and the turn that finished",
			worker)
	}

	prompts := s.promptsAfter(t, 0)
	last := prompts[len(prompts)-1]
	at := func(word string) int { return strings.Index(last, "results for "+word) }
	if at("one") < 0 || at("two") < at("one") || at("three") < at("two") {
		t.Errorf("the three answers are not in the order they were asked for:\n%s", last)
	}

	said := false
	for _, event := range eventsOfType(t, s.store, EventTurnCalls) {
		if strings.Contains(string(event.Payload), `"n":3`) {
			said = true
		}
	}
	if !said {
		t.Error("nothing on the record says the turn made three calls")
	}
}

func TestATurnThatLooksAndThenActsRunsBoth(t *testing.T) {
	clicked := browserPage("https://rooms.example/details", "The form is open")
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price three", Brief: threeBrief,
	},
		model.MockRule{
			When: threeBrief, Unless: "<call_output>", Times: 1,
			Call: model.Calls("web", `{"query":"one"}`),
			Also: []*model.MockCall{
				model.Calls(schema.LocatorClick,
					`{"role":"button","name":"More photos","nth":null,"at":null}`),
			},
		},
		model.MockRule{
			When:  "<call_output>",
			Reply: "Priced.",
		},
	)
	s.runner.Web = answering{}
	s.fake.Snapshots = []string{clicked}
	s.fake.ToolList = runCodeTools()
	s.fake.Refs = theRoomRefs

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	acted := false
	for _, call := range s.fake.Last().Calls() {
		if strings.Contains(call, "errata: acting") && strings.Contains(call, "More photos") {
			acted = true
		}
	}
	if !acted {
		t.Errorf("the hand the turn called never ran: %v", s.fake.Last().Calls())
	}

	prompts := s.promptsAfter(t, 0)
	last := prompts[len(prompts)-1]
	looked, pressed := strings.Index(last, `"text":"results for one"`),
		strings.Index(last, "The form is open")
	if looked < 0 || pressed < 0 {
		t.Fatalf("the turn's two calls were not both answered:\n%s", last)
	}
	if pressed < looked {
		t.Errorf("the answers are not in the order they were called:\n%s", last)
	}
}

const threeBrief = "price the three of them"

type answering struct{}

func (answering) Name() string { return "answering" }

func (answering) Search(_ context.Context, query string) (string, error) {
	return "results for " + query, nil
}
