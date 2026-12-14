package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const kyotoAsk = "find me three well-reviewed hostels in Kyoto for two nights"

func TestALookIsOneStepAndTwoWorkerCalls(t *testing.T) {
	c := loop(t,

		model.MockRule{
			When: kyotoAsk, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"well reviewed hostels Kyoto"}`),
			Also: []*model.MockCall{
				model.Calls(schema.Web, `{"query":"Kyoto hostel dorm prices November"}`),
			},
		},
		model.MockRule{
			When:  "<call_output>",
			Reply: "Three that fit, with what a bed costs. Not live availability.",
		},
	)
	c.Runner.Web = fixedIndex("three hostels and their rates")
	inbound, err := c.Inbound(context.Background(), "whatsapp", kyotoAsk)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()
	if taskID == "" {
		t.Fatalf("the message opened no work: %v", inbound.Kinds())
	}

	steps, err := c.Store.ListSteps(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Fatalf("steps = %+v, want the one the task opened with", steps)
	}
	if root, _ := steps[0].Meta[MetaRoot].(bool); !root {
		t.Errorf("the step is not the one the task opened with: %+v", steps[0].Meta)
	}
	if steps[0].Brief != kyotoAsk {
		t.Errorf("the brief is not the ask: %q", steps[0].Brief)
	}

	if hasEvent(t, c, taskID, EventPlanMade) {
		t.Error("a plan turn ran")
	}
	if !hasEvent(t, c, taskID, EventWorkBegun) {
		t.Error("nothing on the record says the work began")
	}

	byRole := map[string]int{}
	for _, payload := range events(t, c, runner.EventRequestCompleted) {
		role, _ := payload["role"].(string)
		byRole[role]++
	}
	if byRole[string(model.SeatAgent)] != 2 {
		t.Errorf("agent calls = %d, want the turn that looked and the turn that "+
			"finished (%v)", byRole[string(model.SeatAgent)], byRole)
	}

	for role, n := range byRole {
		switch model.Seat(role) {
		case model.SeatAgent, model.SeatWriter:
		default:
			t.Errorf("%s calls = %d on a one-step read (%v)", role, n, byRole)
		}
	}
	if status := spanStatus(t, c, taskID); status != store.TaskClosed {
		t.Errorf("span = %s, want it read as over", status)
	}
	if events := taskEvents(t, c, taskID, EventTaskClosed); len(events) != 0 {
		t.Errorf("task.closed events = %d, want none", len(events))
	}

	calls := events(t, c, runner.EventTurnCalls)
	if len(calls) != 1 || calls[0]["n"] != float64(2) {
		t.Errorf("turn.calls = %+v, want the one turn that asked for two things", calls)
	}
}

func TestAWalledPageIsOpenedByAWorkerOnTheSameSpan(t *testing.T) {
	const ask = "read the Notion page and tell me the first heading"
	c := loop(t,
		model.MockRule{
			When: ask, Unless: `name="open"`, Times: 1,
			Call: model.Calls(schema.Open, `{"url":"https://www.notion.so/a-page"}`),
		},
		model.MockRule{
			When: `name="open"`, Unless: `name="spawn"`, Times: 1,
			Call: model.Calls(schema.SpawnTool, `{"title":"Read the page",`+
				`"brief":"the Notion page is drawn by scripts; open it in a browser `+
				`and report the first heading"}`),
		},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1,
			Reply: "Opening it now."},
		model.MockRule{
			When: "<brief>\nRead the page", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url":"https://www.notion.so/a-page","why":"the page is drawn by scripts"}`),
		},
		model.MockRule{
			When: `name="browser_open"`, Times: 1,
			Reply: "The first heading is Roadmap.",
		},
		model.MockRule{When: "The first heading is Roadmap", Times: 1,
			Reply: "The first heading is Roadmap."},
	)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	taskID := inbound.TaskID()
	waitUntil(t, "the worker to open the page", func() bool {
		return hasEvent(t, c, taskID, runner.EventBrowserOpened)
	})
	c.Wait()

	steps, err := c.Store.ListSteps(taskID)
	if err != nil || len(steps) != 2 {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
	for _, step := range steps {
		if step.Kind == store.KindExecutor {
			t.Errorf("an executor step was raised for a walled page")
		}
	}
	if hasEvent(t, c, taskID, "task.handed_off") {
		t.Error("the look handed its work off")
	}
	if hasEvent(t, c, taskID, runner.EventStepTold) {
		t.Error("the owner was written to rather than the page being opened")
	}

	derived := taskEvents(t, c, taskID, EventAccessDerived)
	if len(derived) == 0 {
		t.Fatal("nothing recorded what the step reached")
	}
	found := false
	for _, event := range derived {
		if strings.Contains(string(event.Payload), "notion.so") &&
			strings.Contains(string(event.Payload), `"read"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("access.derived = %+v, want a read on notion.so", derived)
	}
}

func TestTheWindowOneTurnSawIsTheFrontOfTheNext(t *testing.T) {
	const ask = "what time does the hardware shop shut"
	c := loop(t,
		model.MockRule{
			When: ask, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"hardware shop hours"}`),
		},
		model.MockRule{When: "<call_output>", Reply: "It shuts at six."},
	)
	c.Runner.Web = fixedIndex("the shop shuts at six")
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	turns := shownOf(t, c)
	if len(turns) < 2 {
		t.Fatalf("loop turns = %d, want the turn that looked and the turn that "+
			"answered", len(turns))
	}

	for i, turn := range turns {
		if strings.Contains(turn, "<now>") {
			t.Errorf("turn %d carries a clock, and nothing writes one:\n%s", i, theEnd(turn))
		}
		if strings.Contains(turn, "<state>\n") {
			t.Errorf("turn %d carries an open list, and nothing writes one:\n%s",
				i, theEnd(turn))
		}
	}

	answered := false
	for _, turn := range turns {
		if strings.Contains(turn, "<answer at=\"") {
			answered = true
		}
	}
	if !answered {
		t.Errorf("no answer in the window carries the moment it was produced:\n%s",
			theEnd(turns[len(turns)-1]))
	}

	for i := 1; i < len(turns); i++ {
		if !strings.HasPrefix(turns[i], turns[i-1]) {
			t.Errorf("turn %d rewrote the prompt turn %d was called on, from:\n%s",
				i, i-1, parted(turns[i-1], turns[i]))
		}
	}
}

func TestTheHeadIsTheSameOnEveryTurnOfARun(t *testing.T) {
	const ask = "what time does the hardware shop shut"
	c := loop(t,
		model.MockRule{
			When: ask, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"hardware shop hours"}`),
		},
		model.MockRule{
			When: "<call_output>", Unless: "closing time", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"closing time"}`),
		},
		model.MockRule{When: "<call_output>", Reply: "It shuts at six."},
	)
	c.Runner.Web = fixedIndex("the shop shuts at six")
	c.Now = stepping(time.Now())
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "Tell the owner when the shop reopens", Carrier: "the loop"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeExact,
		At: c.now().Add(time.Hour), Prompt: "Check the shop's hours again."}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "The hardware shop", Brief: "the one on Manhattan Ave"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	turns := shownOf(t, c)
	if len(turns) < 3 {
		t.Fatalf("loop turns = %d, want the two that looked and the one that "+
			"answered", len(turns))
	}

	for i, turn := range turns {
		for _, gone := range []string{"<state>\n", "<wakes>", "<standing>", entry.ID,
			"Tell the owner when the shop reopens", "The hardware shop"} {
			if strings.Contains(turn, gone) {
				t.Errorf("turn %d carries %q, and nothing writes one:\n%s",
					i, gone, theEnd(turn))
			}
		}
	}

	heads := systemsOf(t, c)
	if len(heads) != len(turns) {
		t.Fatalf("heads = %d, turns = %d", len(heads), len(turns))
	}
	for i := 1; i < len(heads); i++ {
		if heads[i] != heads[0] {
			t.Errorf("the head was rewritten at turn %d:\n%s",
				i, parted(heads[0], heads[i]))
		}
	}
}

func systemsOf(t *testing.T, c *Core) []string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind != turnlog.KindModel || turn.Seat != turnlog.SeatAgent {
			continue
		}
		out = append(out, turn.System)
	}
	return out
}

func TestARestartDropsTheSnapshotsAnOlderWindowCarriedAndWritesTheLedgerAfresh(t *testing.T) {
	fake := browser.NewFake()
	c := loopWith(t, fake,
		model.MockRule{When: "the meter reads 40917", Reply: "Noted."},
		model.MockRule{When: "and the landlord", Reply: "I will tell them."})
	if _, err := c.Inbound(context.Background(), "whatsapp", "the meter reads 40917"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	stale := append(append([]model.Item(nil), c.win(c.loopChannel()).items...),
		model.UserItem("<state as-of=\"Sunday, September 20, 2026, 9:41 AM EDT\">\n"+
			"<item id=\"b1\" kind=\"entry\" status=\"pending\">Chase the landlord</item>\n"+
			"</state>"),
		model.UserItem("<now>\nSunday, September 20, 2026, 9:41 AM EDT\n</now>"))
	items, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.SaveWindow(c.loopChannel(), store.Window{Items: string(items)}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Store.OpenEntry(store.EntryInput{
		Title:   "Ply signing ticket bought or the owner told what blocks it",
		Carrier: "this conversation"}); err != nil {
		t.Fatal(err)
	}

	restarted := New(c.Store, c.Models, fake)
	t.Cleanup(restarted.Wait)
	for _, item := range restarted.win(restarted.loopChannel()).items {
		if runner.IsStateBlock(item) || runner.IsClockBlock(item) {
			t.Fatalf("the window read back still carries %q", item.Text)
		}
	}
	if _, err := restarted.Inbound(context.Background(), "whatsapp", "and the landlord"); err != nil {
		t.Fatal(err)
	}
	restarted.Wait()

	last := lastShown(t, restarted)
	if strings.Contains(last, "Chase the landlord") {
		t.Errorf("the first turn after a restart carries the stale open list:\n%s",
			theEnd(last))
	}
	if strings.Count(last, "<state>\n") != 1 || !strings.Contains(last, "Ply signing ticket") {
		t.Errorf("the first turn after a restart does not carry the open list as it "+
			"stands:\n%s", theEnd(last))
	}
	if strings.Contains(last, "<now>") {
		t.Errorf("the first turn after a restart carries a clock:\n%s", theEnd(last))
	}
}

func momentOf(t *testing.T, stamp string) time.Time {
	t.Helper()
	at, err := time.Parse(prompts.MomentFormat, stamp)
	if err != nil {
		t.Fatalf("a snapshot is labelled %q, which is not a moment: %v", stamp, err)
	}
	return at
}

func stepping(from time.Time) func() time.Time {
	var mu sync.Mutex
	at := from
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		at = at.Add(time.Minute)
		return at
	}
}

func parted(was, now string) string {
	at := 0
	for at < len(was) && at < len(now) && was[at] == now[at] {
		at++
	}
	from := max(at-200, 0)
	return fmt.Sprintf("… %s\nwas  %s\nnow  %s", was[from:at],
		upTo(was[at:], 200), upTo(now[at:], 200))
}

func upTo(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "…"
}
