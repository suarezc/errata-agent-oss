package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const fiveBrief = "say what you have and price the two of them"

func TestEveryCallOfATurnRunsInTheOrderItWasCalled(t *testing.T) {
	const (
		first  = "Starting on the two of them now."
		second = "Both are in stock."
		third  = "Priced — the cheaper is the first."
	)
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Price two", Brief: fiveBrief,
	},
		model.MockRule{
			When: fiveBrief, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+first+
				`","kind":null,"attach":null}]}`),
			Also: []*model.MockCall{
				model.Calls(schema.TellTool, `{"messages":[{"text":"`+second+
					`","kind":null,"attach":null}]}`),
				model.Calls("web", `{"query":"one"}`),
				model.Calls("web", `{"query":"two"}`),
				model.Calls(schema.TellTool, `{"messages":[{"text":"`+third+
					`","kind":null,"attach":null}]}`),
			},
		},
		model.MockRule{When: "<call_output>", Reply: "Done."},
	)
	s.runner.Web = answering{}
	heard := &said{}
	s.reach(heard)

	status, summary := s.runStep(t, s.step, false)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	messages := heard.messages()
	if len(messages) != 3 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	for i, want := range []string{first, second, third} {
		if messages[i].Body != want {
			t.Errorf("message %d = %q, want %q", i+1, messages[i].Body, want)
		}
	}

	if told := s.told(t); len(told) != 3 {
		t.Errorf("told artifacts = %d, want the three the turn said", len(told))
	}

	last := s.promptsAfter(t, 0)
	said := last[len(last)-1]
	at := func(word string) int { return strings.Index(said, word) }
	order := []int{at(first), at(second), at("results for one"), at("results for two"), at(third)}
	for i, where := range order {
		if where < 0 {
			t.Fatalf("call %d of the turn was not answered:\n%s", i+1, said)
		}
		if i > 0 && where < order[i-1] {
			t.Fatalf("the turn's answers are out of order:\n%s", said)
		}
	}

	if strings.Contains(said, "not run") {
		t.Errorf("a call of the turn was refused:\n%s", said)
	}

	counted := false
	for _, event := range eventsOfType(t, s.store, EventTurnCalls) {
		if strings.Contains(string(event.Payload), `"n":5`) {
			counted = true
		}
	}
	if !counted {
		t.Error("nothing on the record says the turn made five calls")
	}
}

func TestAFillAfterAClickRunsOnThePageTheClickLeft(t *testing.T) {
	const brief = "open the form and put the name in"

	clicked := browserPage("https://rooms.example/details", "The form is open")
	filled := browserPage("https://rooms.example/details", "The name is in the box")
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Fill it in", Brief: brief,
	},
		model.MockRule{
			When: brief, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.LocatorClick,
				`{"role":"button","name":"More photos","nth":null,"at":null}`),
			Also: []*model.MockCall{
				model.Calls(schema.LocatorFill, `{"label":"Name","text":"Alex Rivera"}`),
			},
		},
		model.MockRule{When: "<call_output>", Reply: "Filled in."},
	)
	s.fake.Snapshots = []string{clicked, filled}
	s.fake.ToolList = runCodeTools()
	s.fake.Refs = theRoomRefs

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	clickAt, fillAt := -1, -1
	calls := s.fake.Last().Calls()
	for i, call := range calls {
		if !strings.Contains(call, "errata: acting") {
			continue
		}
		if strings.Contains(call, "More photos") {
			clickAt = i
		}
		if strings.Contains(call, `"Name"`) || strings.Contains(call, "Alex Rivera") {
			fillAt = i
		}
	}
	if clickAt < 0 || fillAt < 0 {
		t.Fatalf("the turn's two hands did not both run: %v", calls)
	}
	if fillAt < clickAt {
		t.Errorf("the fill ran before the click it was called after: %v", calls)
	}

	last := s.promptsAfter(t, 0)
	said := last[len(last)-1]
	after, then := strings.Index(said, "The form is open"), strings.Index(said, "The name is in the box")
	if after < 0 || then < 0 || then < after {
		t.Errorf("the fill did not answer with the page after the click's:\n%s", said)
	}
}

func TestAnActThatFailsDoesNotStopTheRestOfTheTurn(t *testing.T) {
	const brief = "tell them, hire somebody, tell them again"
	const before = "Looking at it now."
	const after = "Nobody could be put on it."
	s := scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Three acts", Brief: brief,
	},
		model.MockRule{
			When: brief, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+before+
				`","kind":null,"attach":null}]}`),
			Also: []*model.MockCall{
				model.Calls(schema.SpawnTool,
					`{"title":"Draft the memo","brief":"draft the memo from the reading"}`),
				model.Calls(schema.TellTool, `{"messages":[{"text":"`+after+
					`","kind":null,"attach":null}]}`),
			},
		},
		model.MockRule{When: "<call_output>", Reply: "Said."},
	)

	s.runner.Spawn = nil
	heard := &said{}
	s.reach(heard)

	status, summary := s.runStep(t, s.step, false)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	messages := heard.messages()
	if len(messages) != 2 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if messages[0].Body != before || messages[1].Body != after {
		t.Errorf("the owner heard %q then %q", messages[0].Body, messages[1].Body)
	}

	last := s.promptsAfter(t, 0)
	said := last[len(last)-1]
	failed := strings.Index(said, schema.ReasonNotOnThisServer)
	if failed < 0 {
		t.Fatalf("the call that failed was not answered:\n%s", said)
	}
	if failed < strings.Index(said, before) || failed > strings.Index(said, after) {
		t.Errorf("the failure is not in the place the call was made:\n%s", said)
	}
}

func browserPage(url, heading string) string {
	return "- Page URL: " + url + "\n- Page Title: The garden-side room\n" +
		"- Page Snapshot:\n- heading \"" + heading + "\" [ref=e1]\n" +
		"- button \"More photos\" [ref=e2]\n" +
		"- textbox \"Name\" [ref=e4]"
}
