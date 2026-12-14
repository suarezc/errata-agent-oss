package core

import (
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	checkoutAsk   = "book me the garden-side room at the hostel"
	checkoutTitle = "The hostel checkout"
	readyAsk      = "alright im ready"
)

func spansOf(t *testing.T, c *Core) []store.Task {
	t.Helper()
	spans, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	return spans
}

func TestAMessageWhileAWorkerIsWorkingJoinsItsSpan(t *testing.T) {
	holding := make(chan struct{})
	stillGoing := telling2(readyAsk, "Still going — I will say when it is through.")
	c := loop(t,

		model.MockRule{
			When: checkoutAsk, Unless: `name="spawn"`, Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"`+checkoutTitle+`","brief":"reach the review page"}`),
		},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1,
			Call: tellCall("On it.")},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: ""},

		model.MockRule{
			When: "<brief>\n" + checkoutTitle, Times: 1,
			Hold: holding, Reply: "The room is held and the page accepted the card.",
		},
		stillGoing[0], stillGoing[1],
	)
	channel := carries(c, false)

	c.Read(checkoutAsk)
	if !waitFor(func() bool { return len(spansOf(t, c)) == 1 }) {
		t.Fatal("the first message opened no work order")
	}
	first := spansOf(t, c)[0]
	if !waitFor(func() bool { return c.liveWorkers() == 1 }) {
		t.Fatal("no worker ever started")
	}

	if !waitFor(func() bool { return loopIdle(c) && len(channel.bodies()) == 1 }) {
		t.Fatalf("the loop never finished its first run: %q", channel.bodies())
	}

	c.Read(readyAsk)
	if !waitFor(func() bool { return len(channel.bodies()) == 2 }) {
		t.Fatalf("the second message was never answered: %q", channel.bodies())
	}
	close(holding)
	c.Wait()

	if spans := spansOf(t, c); len(spans) != 1 {
		for _, span := range spans {
			t.Logf("span %s: %q", span.ID, span.Goal)
		}
		t.Fatalf("%d work orders for one piece of work, want the one", len(spans))
	}

	joined := events(t, c, EventLoopJoined)
	if len(joined) == 0 {
		t.Fatal("nothing on the record says a run joined work in flight")
	}
	if joined[0]["how"] != "conversation" {
		t.Errorf("loop.joined = %+v, want the span this conversation was working in",
			joined[0])
	}

	artifacts, err := c.Store.ListArtifacts(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	answers := 0
	for _, artifact := range artifacts {
		if artifact.Kind == store.KindAnswer {
			answers++
		}
	}
	if answers != 2 {
		t.Errorf("answers under the span = %d, want both of them", answers)
	}
}

func TestAConversationWithNoMemoryJoinsTheSpanTheLedgerNames(t *testing.T) {
	c := loop(t, telling2(readyAsk,
		"Still going — the card is in and I am on the review page.")...)
	carries(c, false)

	span, err := c.Store.CreateTask(checkoutAsk, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := c.Store.AddStep(store.StepInput{
		TaskID: span.ID, Kind: store.KindWorker,
		Title: checkoutTitle, Brief: "reach the review page",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := c.Store.ClaimStep(worker.ID); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if _, err := c.Store.OpenEntry(store.EntryInput{
		Title: "The hostel room is booked and paid for", TaskID: span.ID,
	}); err != nil {
		t.Fatal(err)
	}

	c.Read(readyAsk)
	c.Wait()

	if spans := spansOf(t, c); len(spans) != 1 || spans[0].ID != span.ID {
		t.Fatalf("%d work orders, want the one the ledger names (%s)", len(spans), span.ID)
	}
	joined := events(t, c, EventLoopJoined)
	if len(joined) != 1 || joined[0]["how"] != "ledger" {
		t.Fatalf("loop.joined = %+v, want the span the open ledger names", joined)
	}
}

func TestARunDoesNotJoinASpanThatIsOver(t *testing.T) {
	c := loop(t, append(telling2(menuAsk, menuSaid),
		telling2(otherAsk, otherSaid)...)...)
	channel := carries(c, false)

	c.Read(menuAsk)
	c.Wait()
	if !waitFor(func() bool { return len(channel.bodies()) == 1 }) {
		t.Fatal("the first message was never answered")
	}
	first := spansOf(t, c)
	if len(first) != 1 {
		t.Fatalf("%d work orders for the first message", len(first))
	}
	if status := spanStatus(t, c, first[0].ID); status != store.TaskClosed {
		t.Fatalf("the first span reads %s with nothing moving under it", status)
	}

	c.Read(otherAsk)
	c.Wait()
	if !waitFor(func() bool { return len(channel.bodies()) == 2 }) {
		t.Fatal("the second message was never answered")
	}
	if spans := spansOf(t, c); len(spans) != 2 {
		t.Fatalf("%d work orders, want one for each of two asks nothing joined",
			len(spans))
	}
	if joined := events(t, c, EventLoopJoined); len(joined) != 0 {
		t.Errorf("loop.joined = %+v over a span that was over", joined)
	}
}
