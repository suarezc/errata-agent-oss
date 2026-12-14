package runner

import (
	"context"
	"encoding/json"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func TestARefFromAnEarlierSnapshotReadsAsTheSameLineNow(t *testing.T) {
	b := &browserTools{}
	b.refs.read("- button \"Save dates\" [ref=f1e22]\n- button \"Save dates\" [ref=f1e30]\n- link \"Guide\" [ref=f1e4]")
	b.refs.read("- link \"Guide\" [ref=f2e4]\n- button \"Save dates\" [ref=f2e22]\n- button \"Save dates\" [ref=f2e31]")

	call := b.carry(model.FunctionCall{Name: "click", Arguments: []byte(`{"at":"ref=f1e30","name":"Save dates"}`)})
	if string(call.Arguments) != `{"at":"ref=f2e31","name":"Save dates"}` {
		t.Errorf("the second Save dates button was read as %s", call.Arguments)
	}
	call = b.carry(model.FunctionCall{Name: "click", Arguments: []byte(`{"at":"ref=f2e4"}`)})
	if string(call.Arguments) != `{"at":"ref=f2e4"}` {
		t.Errorf("a ref on the page now was changed to %s", call.Arguments)
	}
	call = b.carry(model.FunctionCall{Name: "click", Arguments: []byte(`{"at":"ref=f9e1"}`)})
	if string(call.Arguments) != `{"at":"ref=f9e1"}` {
		t.Errorf("a ref no snapshot showed was changed to %s", call.Arguments)
	}
}

func TestARefHeldAcrossAReattachReadsAsTheSameLineNow(t *testing.T) {
	s := scriptedStep(t, carriedBrief)
	ctx := context.Background()
	session, err := s.fake.Open(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := s.fake.Tools(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	var pages keptPages
	before := &browserTools{}
	before.refs.read("- combobox \"Guests\" [ref=f2e35]\n" +
		"- button \"Confirm Booking for $39.40\" [ref=f3e38] [name=confirm]")
	pages.put(s.step.ID, keptPage{refs: before.refs})

	page, ok := pages.get(s.step.ID)
	if !ok {
		t.Fatal("the page was not kept")
	}
	s.fake.Snapshots = []string{"- Page URL: https://rooms.example/pay\n```yaml\n" +
		"- combobox \"Guests\" [ref=e35]\n- button \"Confirm Booking for $39.40\" [ref=e38]\n```"}
	s.fake.Addresses = map[string]browser.FakeAddress{"e38": {Name: "confirm"}}
	after := &browserTools{runner: s.runner, refs: page.refs, returned: true,
		toolbox: toolbox, eventIDs: ids(s.task.ID, s.step.ID)}
	after.reread(ctx)
	call := after.carry(model.FunctionCall{Name: "click", Arguments: []byte(`{"at":"ref=f3e38"}`)})
	if string(call.Arguments) != `{"at":"ref=e38"}` {
		t.Errorf("the confirm button after the reattach was read as %s", call.Arguments)
	}

	pages.drop(s.step.ID)
	if _, ok := pages.get(s.step.ID); ok {
		t.Error("a dropped page is still kept")
	}
}

func TestAParkedBrowserKeepsItsPageUntilItIsClosed(t *testing.T) {
	s := scriptedStep(t, warmBrief)
	r, ctx := s.runner, context.Background()
	session, err := s.fake.Open(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	r.pages.put(s.step.ID, keptPage{base: "- button \"Continue\" [ref=f2e37]"})
	eventIDs := ids(s.task.ID, s.step.ID)

	r.keepSession(ctx, s.fake, s.step, session, eventIDs, "parked")
	if _, ok := r.pages.get(s.step.ID); !ok {
		t.Fatal("parking dropped the page the model was shown")
	}
	r.closeSession(ctx, s.fake, s.step, session, eventIDs, ReasonFinished)
	if _, ok := r.pages.get(s.step.ID); ok {
		t.Error("closing the browser kept the page")
	}
}

const carriedBrief = "press continue twice"

func carriedPage(frame string) string {
	return "- Page URL: https://shop.example/cart\n- Page Title: Cart\n- Page Snapshot:\n```yaml\n" +
		`- heading "Your cart" [level=1] [ref=` + frame + "e2]\n" +
		`- button "Continue" [ref=` + frame + "e4]\n```"
}

func TestACarriedRefIsOnTheRecord(t *testing.T) {
	s := scriptedStep(t, carriedBrief,
		model.MockRule{
			When: carriedBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://shop.example/cart"}`),
		},
		model.MockRule{
			When: "ref=f1e4", Unless: `"name":"Continue"`, Times: 1,
			Call: model.Calls("click", `{"at":"ref=f1e4","name":"Continue","role":null,"nth":null}`),
		},
		model.MockRule{
			When: `"name":"Continue"`, Unless: `"role":"button"`, Times: 1,
			Call: model.Calls("click", `{"at":"ref=f1e4","name":"Continue","role":"button","nth":null}`),
		},
		model.MockRule{When: `"role":"button"`, Reply: "Pressed it twice."})
	s.fake.Snapshots = []string{carriedPage("f1"), carriedPage("f2")}
	s.fake.Refs = map[string]string{"f1e4": `button "Continue"`, "f2e4": `button "Continue"`}

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	var carried []string
	for _, event := range eventsOfType(t, s.store, EventBrowserResult) {
		var result struct {
			Carried map[string]string `json:"carried"`
		}
		_ = json.Unmarshal(event.Payload, &result)
		if result.Carried["f1e4"] != "" {
			carried = append(carried, result.Carried["f1e4"])
		}
	}
	if len(carried) != 1 || carried[0] != "f2e4" {
		t.Errorf("the record holds carried = %v, want the second press read as f2e4", carried)
	}
}
