package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

var wakeItem = "<" + prompts.LoopWakeBlock + " id="

const pillsPrompt = "Remind him to take his pills."

func everyMorning(at time.Time) []model.MockRule {
	return append(tellingEach(3, wakeItem, "Time for your pills."),
		model.MockRule{
			When: "every morning", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.WakeTool, `{"kind":"clock","at":"`+
				at.Format(time.RFC3339)+`","every":"24h","threshold":60,"prompt":"`+
				pillsPrompt+`","trigger":null,"task":null}`),
		},
		model.MockRule{When: "every morning", Times: 1,
			Call: tellCall("Every morning at seven, then.")},
		model.MockRule{When: "every morning", Times: 1, Reply: ""})
}

func TestAWakeFiresAsAnItemQuotingItsPromptAndACadenceReArms(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	seven := time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, everyMorning(seven)...)
	channel := carries(c, false)

	c.Read("every morning at 7 remind me to take my pills")
	c.Wait()
	if said := channel.bodies(); len(said) != 1 {
		t.Fatalf("the owner was sent %q for the ask that set the wake", said)
	}
	standing, err := c.Store.StandingWakes()
	if err != nil || len(standing) != 1 {
		t.Fatalf("the standing clock holds %+v (%v)", standing, err)
	}
	wake := standing[0]
	if wake.Kind != store.WakeClock || wake.Every != "24h" ||
		wake.ThresholdMin != 60 || wake.Prompt != pillsPrompt {
		t.Fatalf("set as %+v", wake)
	}
	if wake.At != store.Stamp(seven) {
		t.Fatalf("the first fire is %s, want %s", wake.At, store.Stamp(seven))
	}

	hands.set(seven.Add(-time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if said := channel.bodies(); len(said) != 1 {
		t.Fatalf("the wake fired early: %q", said)
	}

	hands.set(seven.Add(time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	said := channel.bodies()
	if len(said) != 2 || said[1] != "Time for your pills." {
		t.Fatalf("the owner was sent %q when the wake fired", said)
	}
	woken := ""
	for _, prompt := range wordsOf(t, c) {
		if strings.Contains(prompt, wakeItem) {
			woken = prompt
		}
	}
	if woken == "" {
		t.Fatal("no turn was handed the wake as an item")
	}
	if !strings.Contains(woken, pillsPrompt) {
		t.Errorf("the item does not quote the prompt:\n%s", woken)
	}
	if !strings.Contains(woken, `id="`+wake.ID+`"`) {
		t.Errorf("the item does not say which wake fired:\n%s", woken)
	}
	fired := events(t, c, EventWakeFired)
	if len(fired) != 1 || fired[0]["wake"] != wake.ID {
		t.Fatalf("wake.fired = %+v", fired)
	}

	armed, err := c.Store.GetWake(wake.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !armed.Standing() || armed.At != store.Stamp(seven.AddDate(0, 0, 1)) {
		t.Fatalf("after the fire: %+v", armed)
	}
	hands.set(seven.Add(2 * time.Hour))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if said := channel.bodies(); len(said) != 2 {
		t.Fatalf("the same morning fired twice: %q", said)
	}

	hands.set(seven.AddDate(0, 0, 1).Add(time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if said := channel.bodies(); len(said) != 3 || said[2] != "Time for your pills." {
		t.Fatalf("the second morning sent %q", said)
	}
}

func TestAnEndedWakeNeverFires(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	seven := time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, everyMorning(seven)...)
	channel := carries(c, false)

	c.Read("every morning at 7 remind me to take my pills")
	c.Wait()
	standing, err := c.Store.StandingWakes()
	if err != nil || len(standing) != 1 {
		t.Fatalf("the standing clock holds %+v (%v)", standing, err)
	}
	out := c.endWake(standing[0].ID)
	if out.Status != WakeEnded || out.Wake != standing[0].ID {
		t.Fatalf("unwake answered %+v", out)
	}

	if again := c.endWake(standing[0].ID); again.Status != schema.StatusRefused ||
		again.Reason != WakeAlreadyEnded {
		t.Errorf("a second unwake answered %+v", again)
	}
	if missing := c.endWake("wake-01M2TES6J0QK7X3N5R9T4V6W1Y"); missing.Status !=
		schema.StatusNotFound {
		t.Errorf("an unwake of nothing answered %+v", missing)
	}

	hands.set(seven.Add(time.Hour))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if said := channel.bodies(); len(said) != 1 {
		t.Fatalf("an ended wake fired: %q", said)
	}
	if fired := events(t, c, EventWakeFired); len(fired) != 0 {
		t.Fatalf("wake.fired = %+v for a wake that was off the clock", fired)
	}

	if row, err := c.Store.GetWake(standing[0].ID); err != nil || row.Ended == "" {
		t.Fatalf("the ended row reads back as %+v (%v)", row, err)
	}
}

func TestAWakeOnASpanThatIsOverStillRunsItsTurn(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base,
		telling(wakeItem, "The vet has an opening on Thursday.")...)

	task, err := c.Store.CreateTask("book the vet", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.Store.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
		Title: "Ring the vet", Brief: "ring them"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.FinishStep(step.ID, store.StepDone, "they are shut", ""); err != nil {
		t.Fatal(err)
	}
	channel := carries(c, false)

	at := base.Add(time.Hour)
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeExact, At: at,
		Prompt: "Ring the vet back about Thursday.", TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	if _, open := state.Task(task.ID); open {
		t.Error("a standing wake held a finished span open")
	}
	if len(state.Wakes) != 1 || state.Wakes[0].ID != wake.ID {
		t.Fatalf("the state carries %+v", state.Wakes)
	}
	if block := LoopState(state); strings.Contains(block, "<wakes>") ||
		strings.Contains(block, "Ring the vet back about Thursday.") {
		t.Errorf("the head carries the standing clock:\n%s", block)
	}
	var clock schema.WakeListResult
	if err := json.Unmarshal([]byte(tools.ListWakes(c.Store)), &clock); err != nil {
		t.Fatal(err)
	}
	if clock.Status != schema.StatusOK || len(clock.Wakes) != 1 ||
		clock.Wakes[0].Wake != wake.ID ||
		!strings.Contains(clock.Wakes[0].Prompt, "Ring the vet back about Thursday.") {
		t.Errorf("wake_list is not the standing clock: %+v", clock)
	}

	hands.set(at.Add(time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if said := channel.bodies(); len(said) != 1 ||
		said[0] != "The vet has an opening on Thursday." {
		t.Fatalf("the owner was sent %q", said)
	}

	after, err := c.Store.GetWake(wake.ID)
	if err != nil || after.Standing() || after.LastFired == "" {
		t.Fatalf("after the one fire: %+v (%v)", after, err)
	}
}

func TestAWakeRefusesWhatItCannotPutOnTheClock(t *testing.T) {
	base := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base)
	good := base.Add(time.Hour).Format(time.RFC3339)
	for _, refused := range []struct {
		what string
		in   schema.WakeArgs
	}{
		{"no prompt", schema.WakeArgs{Kind: "clock", At: good}},
		{"a kind nobody wrote", schema.WakeArgs{Kind: "daily", At: good, Prompt: "x"}},
		{"an unreadable moment", schema.WakeArgs{Kind: "clock", At: "next tuesday",
			Prompt: "x"}},
		{"a moment gone by", schema.WakeArgs{Kind: "clock",
			At: base.Add(-time.Hour).Format(time.RFC3339), Prompt: "x"}},
		{"an interval that is not one", schema.WakeArgs{Kind: "cadence", At: good,
			Every: "every morning", Prompt: "x"}},
	} {
		out := c.setWake(refused.in)
		if out.Status != schema.StatusRefused || out.Detail == "" {
			t.Errorf("%s answered %+v", refused.what, out)
		}
		if word := instructs(out.Detail); word != "" {
			t.Errorf("%s tells the model what to do (%q): %s", refused.what, word, out.Detail)
		}
	}
	if standing, _ := c.Store.StandingWakes(); len(standing) != 0 {
		t.Fatalf("a refused call put %+v on the clock", standing)
	}

	out := c.setWake(schema.WakeArgs{Kind: "cadence", At: good, Every: "2h",
		Prompt: "Check whether the build is green."})
	if out.Status != WakeSet || out.Wake == "" || out.Every != "2h" || out.At == "" {
		t.Fatalf("wake answered %+v", out)
	}
}

const feedbackAsk = "Send this as feedback"

// silentOn answers the owner's message with nothing, so its run opens no task.
func silentOn(unless string) model.MockRule {
	return model.MockRule{When: feedbackAsk, Unless: unless, Times: 1, Reply: ""}
}

func openedGoals(t *testing.T, c *Core) []string {
	t.Helper()
	goals := []string{}
	for _, created := range events(t, c, "task.created") {
		if created["by"] == ClosedByLoop {
			goals = append(goals, created["goal"].(string))
		}
	}
	return goals
}

func TestATaskAWakeOpensTakesTheWakesPromptNotTheOwnersLastMessage(t *testing.T) {
	base := time.Date(2026, 10, 17, 4, 55, 0, 0, time.UTC)
	rules := append([]model.MockRule{silentOn(wakeItem)},
		telling(wakeItem, "The refund has not posted yet.")...)
	c, hands, _ := timed(t, base, rules...)
	carries(c, false)

	c.Read(feedbackAsk)
	c.Wait()
	at := base.Add(time.Hour)
	const prompt = "Check whether the $179.40 refund from JetBlue H-EXAMPL has posted."
	if _, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeExact, At: at,
		Prompt: prompt}); err != nil {
		t.Fatal(err)
	}

	hands.set(at.Add(time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if goals := openedGoals(t, c); len(goals) != 1 || goals[0] != prompt {
		t.Fatalf("the wake's run opened tasks with goals %q, want %q", goals, prompt)
	}
}

func TestATaskAWakeForAnEntryOpensTakesTheEntrysTitle(t *testing.T) {
	base := time.Date(2026, 10, 17, 4, 55, 0, 0, time.UTC)
	rules := append([]model.MockRule{silentOn(wakeItem)},
		telling(wakeItem, "The refund has not posted yet.")...)
	c, hands, _ := timed(t, base, rules...)
	carries(c, false)
	entry, err := c.Store.OpenEntry(store.EntryInput{
		Title: "JetBlue H-EXAMPL refund of $179.40", Carrier: store.HolderYou})
	if err != nil {
		t.Fatal(err)
	}

	c.Read(feedbackAsk)
	c.Wait()
	at := base.Add(time.Hour)
	if _, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeExact, At: at,
		Prompt: "Check the refund.", EntryID: entry.ID}); err != nil {
		t.Fatal(err)
	}

	hands.set(at.Add(time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if goals := openedGoals(t, c); len(goals) != 1 || goals[0] != entry.Title {
		t.Fatalf("the wake's run opened tasks with goals %q, want %q", goals, entry.Title)
	}
}

func TestATaskAnUnreadableWatchOpensTakesTheWatchsPrompt(t *testing.T) {
	base := time.Date(2026, 10, 17, 4, 55, 0, 0, time.UTC)
	const unreadable = "The trigger could not be settled at this fire."
	rules := append([]model.MockRule{
		{When: verdictMarker,
			Call: verdictCall(store.VerdictUnreadable, false, "the account is signed out")},
		silentOn(unreadable)},
		telling(unreadable, "I could not read the account.")...)
	c, hands, _ := timed(t, base, rules...)
	carries(c, false)

	c.Read(feedbackAsk)
	c.Wait()
	fire := base.Add(time.Hour)
	wake := roomWatch(t, c, fire, "")

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if goals := openedGoals(t, c); len(goals) != 1 || goals[0] != wake.Prompt {
		t.Fatalf("the watch's run opened tasks with goals %q, want %q", goals, wake.Prompt)
	}
}
