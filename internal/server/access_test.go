package server

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/access"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
)

const accessBrief = "read the supplier's price list and say what the part costs"

func TestTheRecordKeepsTheReachAsItIsTaken(t *testing.T) {
	c := newClient(t,
		model.MockRule{
			When: accessBrief, Unless: `name="open"`, Times: 1,
			Call: model.Calls("open", `{"url":"https://www.supplier.example/prices"}`),
		},
		model.MockRule{
			When:  `name="open"`,
			Reply: "The part is $40.",
		},
	)
	task := c.ingest(accessBrief)
	thread := c.waitFor(task.ID, "the reach to be written down", func(th core.Thread) bool {
		return eventTypes(th.Events)[core.EventAccessDerived]
	})

	var declaration access.Declaration
	if err := json.Unmarshal(payloadOf(thread.Events, core.EventAccessDerived),
		&declaration); err != nil {
		t.Fatal(err)
	}
	if declaration.Count != 1 || len(declaration.Needs) != 1 {
		t.Fatalf("access.derived = %+v", declaration)
	}

	need := declaration.Needs[0]
	if need.Domain != "supplier.example" || need.Class != parse.AccessRead {
		t.Errorf("the row = %+v", need)
	}

	if declaration.Via != "open" {
		t.Errorf("via = %q, want the instrument that read the page", declaration.Via)
	}

	if eventTypes(thread.Events)[core.EventPlanAccess] {
		t.Error("a plan declared its access")
	}
}
