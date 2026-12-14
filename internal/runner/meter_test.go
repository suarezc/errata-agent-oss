package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const meterBrief = "read the order page and say what is on it"

func TestNoTurnIsTakenWithTheMeterInFrontOfIt(t *testing.T) {
	s := scriptedStep(t, meterBrief,
		model.MockRule{When: meterBrief, Times: 3,
			Call: model.Calls("search_record", `{"query":"the order page","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},
		model.MockRule{When: meterBrief, Reply: "The order page lists FW-220 at $12.48 a unit."},
	)

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	turns := 0
	for _, turn := range s.turns(t) {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		turns++
		if strings.Contains(turn.Prompt, "<meter") {
			t.Errorf("turn %d carries a meter:\n%s", turn.N, turn.Prompt)
		}
	}
	if turns < 4 {
		t.Fatalf("model turns = %d, want the three searches and the words it ended on", turns)
	}

	step, err := s.store.GetStep(s.step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step.Usage.ModelCalls < 4 || step.Usage.Tokens() == 0 {
		t.Errorf("the step's usage = %+v", step.Usage)
	}
}

func TestNothingStopsAStepByCount(t *testing.T) {
	s := scriptedStep(t, meterBrief,

		model.MockRule{When: meterBrief, Times: 20,
			Call: model.Calls("search_record", `{"query":"still reading","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},

		model.MockRule{When: meterBrief, Times: 39,
			Call: model.Calls("look", `{"at":"ref=e2","find":null,"role":null,"name":null,"whole_page":null}`)},
		model.MockRule{When: meterBrief, Reply: "Read the whole page in the end: FW-220, $12.48 a unit."},
	)

	status, summary := s.run(t)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s — a step was stopped by count", status, summary)
	}
	if !strings.Contains(summary, "$12.48") {
		t.Errorf("summary = %q, want the worker's own finish", summary)
	}
	calls := 0
	for _, turn := range s.turns(t) {
		if turn.Kind == turnlog.KindModel {
			calls++
		}
	}
	if calls < 60 {
		t.Errorf("model turns = %d, want the sixty the script asked for", calls)
	}

	if looped := eventsOfType(t, s.store, EventStepLooped); len(looped) != 0 {
		t.Errorf("step.looped events = %d", len(looped))
	}
}
