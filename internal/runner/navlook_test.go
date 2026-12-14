package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const readThree = "read the three property pages"

func TestThreeNavigationsAreOneTurnAndThreePages(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Read three", Brief: readThree,
	},
		model.MockRule{
			When: readThree, Unless: "<call_output>", Times: 1,
			Call: model.Calls(NavigateTool, `{"url":"https://example.test/one"}`),
			Also: []*model.MockCall{
				model.Calls(NavigateTool, `{"url":"https://example.test/two"}`),
				model.Calls(NavigateTool, `{"url":"https://example.test/three"}`),
			},
		},
		model.MockRule{
			When:  "<call_output>",
			Reply: "Read all three.",
		},
	)

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	navigations, worker := 0, 0
	for _, turn := range s.turns(t) {
		switch turn.Kind {
		case "tool", "action":
			if turn.ToolName == NavigateTool {
				navigations++
			}
		case "model":
			if turn.Seat == "worker" {
				worker++
			}
		}
	}
	if navigations != 3 {
		t.Fatalf("navigations = %d, want the three the turn asked for", navigations)
	}
	if worker != 2 {
		t.Errorf("worker turns = %d, want the turn that asked and the turn that finished",
			worker)
	}

	calls := s.fake.Last().Calls()
	order := []string{}
	for _, call := range calls {

		if strings.HasPrefix(call, NavigateTool) && strings.Contains(call, "example.test") {
			order = append(order, call)
		}
	}
	if len(order) != 3 {
		t.Fatalf("the driver was asked for %v", order)
	}
	for i, want := range []string{"/one", "/two", "/three"} {
		if !strings.Contains(order[i], want) {
			t.Errorf("navigation %d went to %q, want %s", i+1, order[i], want)
		}
	}
	snapshots := 0
	for _, call := range calls {
		if strings.HasPrefix(call, "browser_snapshot") {
			snapshots++
		}
	}
	if snapshots < 3 {
		t.Errorf("pages captured = %d, want one per navigation (%v)", snapshots, calls)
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

func TestAHandBesideANavigationRunsAfterIt(t *testing.T) {
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Read three", Brief: readThree,
	},
		model.MockRule{
			When: readThree, Unless: "<call_output>", Times: 1,
			Call: model.Calls(NavigateTool, `{"url":"https://example.test/one"}`),
			Also: []*model.MockCall{
				model.Calls("click", `{"role":"button","name":"Place order","nth":null,"at":null}`),
			},
		},
		model.MockRule{
			When:  "<call_output>",
			Reply: "Read it.",
		},
	)

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	navigated, clicked := -1, -1
	calls := s.fake.Last().Calls()
	for i, call := range calls {
		if strings.HasPrefix(call, NavigateTool) && strings.Contains(call, "example.test/one") {
			navigated = i
		}
		if strings.Contains(call, "errata: acting") && strings.Contains(call, "Place order") {
			clicked = i
		}
	}
	if navigated < 0 || clicked < 0 {
		t.Fatalf("the turn's two calls did not both run: %v", calls)
	}
	if clicked < navigated {
		t.Errorf("the hand ran before the navigation it was called after: %v", calls)
	}

	for _, prompt := range s.promptsAfter(t, 0) {
		if strings.Contains(prompt, "not run") {
			t.Errorf("a call of the turn was refused:\n%s", prompt)
		}
	}
}

func TestNavigatingDoesNotLoosenWhatAPageMayAskFor(t *testing.T) {
	if runsBeside(NavigateTool) {
		t.Error("a navigation runs beside another call, and one session is one tab")
	}
	for _, hand := range []string{"click", "fill", "type", "select", "check", "press"} {
		if runsBeside(hand) {
			t.Errorf("%q runs beside another call, and a hand changes the page under it",
				hand)
		}
	}
	if runsBeside("browser_file_upload") || runsBeside("submit") {
		t.Error("something that submits runs beside another call")
	}
}

func runsBeside(name string) bool {
	kit := &instruments{}
	return kit.parallel(model.FunctionCall{Name: name})
}

var _ = browser.NewFake
