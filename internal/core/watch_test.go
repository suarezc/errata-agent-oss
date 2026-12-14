package core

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

func TestAWatchIsSetWithItsPartsAndAPlainWakeWithout(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base)
	at := base.Add(2 * time.Minute).Format(time.RFC3339)

	set := c.setWake(schema.WakeArgs{Kind: "cadence", At: at, Every: "2m",
		Prompt: "Tell him the room price dropped.", Trigger: "the price is under $200",
		Watch:       "the double room price at http://site/fixtures/room/",
		Deliverable: "the new price and the link", Stop: "the price is under $200"})
	if set.Status != WakeSet {
		t.Fatalf("the watch was answered %+v", set)
	}
	watch, err := c.Store.GetWake(set.Wake)
	if err != nil {
		t.Fatal(err)
	}
	if !watch.Watching() || watch.Deliverable != "the new price and the link" ||
		watch.Stop != "the price is under $200" {
		t.Fatalf("the watch reads back as %+v", watch)
	}

	plain := c.setWake(schema.WakeArgs{Kind: "clock", At: at, Prompt: "Stretch."})
	if plain.Status != WakeSet {
		t.Fatalf("the plain wake was answered %+v", plain)
	}
	if row, _ := c.Store.GetWake(plain.Wake); row.Watching() || row.Stop != "" {
		t.Fatalf("a plain wake reads back as %+v", row)
	}

	for name, args := range map[string]schema.WakeArgs{
		"a watch with no trigger": {Kind: "cadence", At: at, Every: "2m",
			Prompt: "Tell him.", Watch: "the page"},
		"a stop with no watch": {Kind: "cadence", At: at, Every: "2m",
			Prompt: "Tell him.", Stop: "it is over"},
	} {
		out := c.setWake(args)
		if out.Status != schema.StatusRefused || out.Reason != schema.ReasonBadArguments {
			t.Errorf("%s was answered %+v", name, out)
		}
	}
	if standing, _ := c.Store.StandingWakes(); len(standing) != 2 {
		t.Errorf("the clock holds %d wakes, want the watch and the plain one", len(standing))
	}
}

func roomWatch(t *testing.T, c *Core, at time.Time, stop string) store.Wake {
	t.Helper()
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeCadence, At: at,
		Every: "2m", Prompt: "Tell him the room price dropped.",
		Trigger: "the price is under $200", Watch: "the room price at http://site/room/",
		Deliverable: "the new price and the link", Stop: stop})
	if err != nil {
		t.Fatal(err)
	}
	return wake
}

func loopItems(t *testing.T, c *Core) []string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		return nil
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindItem {
			out = append(out, turn.ToolOutput)
		}
	}
	return out
}

func TestAFalseVerdictIsRecordedAndReachesNoTurn(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, model.MockRule{When: verdictMarker,
		Call: verdictCall(store.VerdictFalse, false, "the room is $240")})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "")

	for i := 1; i <= 2; i++ {
		hands.set(fire.Add(time.Duration(i-1)*2*time.Minute + 10*time.Second))
		c.Tick(context.Background(), hands.now())
		c.Wait()
		judged, err := c.Store.GetWake(wake.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !judged.Standing() || judged.Verdict != store.VerdictFalse || judged.Falses != i {
			t.Fatalf("after fire %d the watch reads %+v", i, judged)
		}
	}
	verdicts := events(t, c, EventWatchJudged)
	if len(verdicts) != 2 || verdicts[0]["trigger"] != store.VerdictFalse ||
		verdicts[0]["why"] != "the room is $240" || verdicts[1]["falses"] != float64(2) {
		t.Fatalf("watch.judged = %+v", verdicts)
	}
	if items := loopItems(t, c); len(items) != 0 {
		t.Errorf("a false verdict put %q on the loop's window", items)
	}
	if words := wordsOf(t, c); len(words) != 0 {
		t.Errorf("a false verdict started %d turns", len(words))
	}
	if said := events(t, c, EventLoopSaid); len(said) != 0 {
		t.Errorf("a false verdict said %+v", said)
	}

	if _, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeClock,
		At: fire.Add(time.Hour), Prompt: "Stretch."}); err != nil {
		t.Fatal(err)
	}
	var clock schema.WakeListResult
	if err := json.Unmarshal([]byte(tools.ListWakes(c.Store)), &clock); err != nil {
		t.Fatal(err)
	}
	if clock.Status != schema.StatusOK || len(clock.Wakes) != 2 {
		t.Fatalf("wake_list answered %+v", clock)
	}
	watchRow, plainRow := clock.Wakes[0], clock.Wakes[1]
	if watchRow.Wake != wake.ID || watchRow.Watch != "the room price at http://site/room/" ||
		watchRow.Verdict != store.VerdictFalse || watchRow.Falses != 2 || watchRow.Judged == "" {
		t.Errorf("the watch's row is %+v", watchRow)
	}
	if plainRow.Watch != "" || plainRow.Verdict != "" || plainRow.Judged != "" ||
		plainRow.Falses != 0 {
		t.Errorf("the plain wake's row is %+v", plainRow)
	}
	read := tools.ReadRecord(c.Store, wake.ID, nil)
	if !strings.Contains(read, `verdict=\"false\"`) || !strings.Contains(read, "<watch>") {
		t.Errorf("read of the watch says:\n%s", read)
	}
}

func TestAStopVerdictEndsTheWatchWithOneItem(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, model.MockRule{When: verdictMarker,
		Call: verdictCall(store.VerdictFalse, true, "the sale shows closed")})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "the sale is closed")

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	ended, err := c.Store.GetWake(wake.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Standing() {
		t.Fatalf("the watch is still on the clock: %+v", ended)
	}
	if stopped := events(t, c, EventWatchStopped); len(stopped) != 1 ||
		stopped[0]["why"] != "the sale shows closed" {
		t.Fatalf("watch.stopped = %+v", stopped)
	}
	if endedEvents := events(t, c, EventWakeEnded); len(endedEvents) != 1 {
		t.Errorf("wake.ended = %+v", endedEvents)
	}
	items := loopItems(t, c)
	if len(items) != 1 || !strings.Contains(items[0], `stopped="yes"`) ||
		!strings.Contains(items[0], wake.ID) || !strings.Contains(items[0], "the sale is closed") ||
		!strings.Contains(items[0], "Tell him the room price dropped.") {
		t.Fatalf("the loop's window holds %q", items)
	}
	if steps := workerSteps(t, c); len(steps) != 0 {
		t.Errorf("a stop with a false trigger started workers %+v", steps)
	}

	hands.set(fire.Add(3 * time.Minute))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if verdicts := events(t, c, EventWatchJudged); len(verdicts) != 1 {
		t.Errorf("a stopped watch fired again: %+v", verdicts)
	}
}

func TestAnUnreadableVerdictDeliversOneItemAndKeepsTheCadence(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, model.MockRule{When: verdictMarker,
		Call: verdictCall(store.VerdictUnreadable, false, "the page answered 503")})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "")

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	after, err := c.Store.GetWake(wake.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Standing() || after.At != store.Stamp(fire.Add(2*time.Minute)) ||
		after.Verdict != store.VerdictUnreadable || after.Falses != 0 {
		t.Fatalf("after an unreadable fire the watch reads %+v", after)
	}
	items := loopItems(t, c)
	if len(items) != 1 || !strings.Contains(items[0], `unreadable="yes"`) ||
		!strings.Contains(items[0], "the page answered 503") ||
		!strings.Contains(items[0], "fires next at") {
		t.Fatalf("the loop's window holds %q", items)
	}
	if steps := workerSteps(t, c); len(steps) != 0 {
		t.Errorf("an unreadable fire started workers %+v", steps)
	}
}

const watcherMarker = "you were started to do the work that follows from it"

func TestATrueVerdictStartsOneWatcherWithTheEarlierArtifacts(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base,
		model.MockRule{When: verdictMarker,
			Call: verdictCall(store.VerdictTrue, false, "the room is $180")},
		model.MockRule{When: watcherMarker, Reply: "The room is $180 now, down from $240."})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "")

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	steps := workerSteps(t, c)
	if len(steps) != 1 {
		t.Fatalf("a true verdict started %d workers", len(steps))
	}
	first := steps[0]
	if first.Meta[store.StepMetaWatch] != wake.ID ||
		!strings.Contains(first.Brief, "the new price and the link") ||
		!strings.Contains(first.Brief, "the room is $180") ||
		!strings.Contains(first.Brief, "No worker on this watch has written anything before.") {
		t.Fatalf("the watcher was briefed %+v", first)
	}
	if strings.Contains(first.Brief, "Tell him the room price dropped.") {
		t.Errorf("the watcher was handed the prompt:\n%s", first.Brief)
	}
	delivered := events(t, c, EventWatchDelivered)
	if len(delivered) != 1 || delivered[0]["wake"] != wake.ID {
		t.Fatalf("watch.delivered = %+v", delivered)
	}
	items := loopItems(t, c)
	if len(items) != 1 || !strings.Contains(items[0], `watch="`+wake.ID+`"`) ||
		!strings.Contains(items[0], "The room is $180 now, down from $240.") ||
		!strings.Contains(items[0], "Tell him the room price dropped.") {
		t.Fatalf("the loop's window holds %q", items)
	}
	if words := wordsOf(t, c); len(words) == 0 {
		t.Error("the watcher's report started no turn")
	}
	written, err := c.Store.WatchArtifacts(wake.ID, 10)
	if err != nil || len(written) == 0 {
		t.Fatalf("the watcher wrote %+v (%v)", written, err)
	}

	hands.set(fire.Add(2*time.Minute + 10*time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	steps = workerSteps(t, c)
	if len(steps) != 2 {
		t.Fatalf("the second true fire left %d workers", len(steps))
	}
	second := steps[0]
	if second.ID == first.ID {
		second = steps[1]
	}
	if !strings.Contains(second.Brief, written[0].ID) || !strings.Contains(second.Brief, "<earlier>") {
		t.Errorf("the second watcher was not handed %s:\n%s", written[0].ID, second.Brief)
	}
}

func TestATrueVerdictWithNoFreeWorkerIsHeldForALaterTick(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base,
		model.MockRule{When: verdictMarker, Times: 1,
			Call: verdictCall(store.VerdictTrue, false, "the room is $180")},
		model.MockRule{When: watcherMarker, Reply: "The room is $180 now."})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "")

	c.workers.Store(LiveWorkers)
	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if steps := workerSteps(t, c); len(steps) != 0 {
		t.Fatalf("a watcher started with every slot taken: %+v", steps)
	}
	if held := events(t, c, EventWatchHeld); len(held) != 1 || held[0]["wake"] != wake.ID {
		t.Fatalf("watch.held = %+v", held)
	}
	if row, _ := c.Store.GetWake(wake.ID); row.Held == "" {
		t.Fatal("the held delivery is not on the row")
	}

	hands.set(fire.Add(30 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if steps := workerSteps(t, c); len(steps) != 0 {
		t.Fatalf("a watcher started while every slot was still taken: %+v", steps)
	}

	c.workers.Store(0)
	hands.set(fire.Add(45 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if steps := workerSteps(t, c); len(steps) != 1 ||
		!strings.Contains(steps[0].Brief, "the room is $180") {
		t.Fatalf("the held delivery started %+v", steps)
	}
	if row, _ := c.Store.GetWake(wake.ID); row.Held != "" {
		t.Errorf("the delivery is still held: %q", row.Held)
	}
	if verdicts := events(t, c, EventWatchJudged); len(verdicts) != 1 {
		t.Errorf("the held delivery ran the verdict step again: %+v", verdicts)
	}
}

func workerSteps(t *testing.T, c *Core) []store.Step {
	t.Helper()
	tasks, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	out := []store.Step{}
	for _, task := range tasks {
		steps, err := c.Store.ListSteps(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			if step.Kind == store.KindWorker {
				out = append(out, step)
			}
		}
	}
	return out
}

func TestAPlainWakeDueWithAWatchFiresAsBeforeAndIsNotJudged(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base, model.MockRule{When: verdictMarker,
		Call: verdictCall(store.VerdictFalse, false, "the room is $240")})
	fire := base.Add(2 * time.Minute)
	watch := roomWatch(t, c, fire, "")
	plain, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeClock, At: fire,
		Prompt: pillsPrompt})
	if err != nil {
		t.Fatal(err)
	}

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()

	items := loopItems(t, c)
	if len(items) != 1 || !strings.Contains(items[0], `id="`+plain.ID+`"`) ||
		!strings.Contains(items[0], pillsPrompt) || strings.Contains(items[0], watch.ID) {
		t.Fatalf("the loop's window holds %q, want the plain wake's item alone", items)
	}
	verdicts := events(t, c, EventWatchJudged)
	if len(verdicts) != 1 || verdicts[0]["wake"] != watch.ID {
		t.Fatalf("watch.judged = %+v, want the watch's one verdict", verdicts)
	}
	for _, fired := range events(t, c, EventWakeFired) {
		if fired["wake"] == plain.ID && fired["watch"] != nil {
			t.Errorf("the plain wake's fire is marked a watch: %+v", fired)
		}
	}
	if ended, _ := c.Store.GetWake(plain.ID); ended.Standing() || ended.Verdict != "" {
		t.Errorf("the one-shot plain wake reads %+v after its fire", ended)
	}
}

func TestAFireWhileItsWatcherRunsIsClaimedAndNotJudged(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, hands, _ := timed(t, base,
		model.MockRule{When: verdictMarker,
			Call: verdictCall(store.VerdictTrue, false, "the room is $180")},
		model.MockRule{When: watcherMarker, Reply: "The room is $180 now."})
	fire := base.Add(2 * time.Minute)
	wake := roomWatch(t, c, fire, "")

	hands.set(fire.Add(10 * time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	steps := workerSteps(t, c)
	if len(steps) != 1 {
		t.Fatalf("the first true fire started %d workers", len(steps))
	}
	running := steps[0].ID
	c.mu.Lock()
	c.live = map[string]*window{running: {}}
	c.mu.Unlock()

	hands.set(fire.Add(2*time.Minute + 10*time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if verdicts := events(t, c, EventWatchJudged); len(verdicts) != 1 {
		t.Fatalf("a fire while the watcher ran was judged: %+v", verdicts)
	}
	fired := events(t, c, EventWakeFired)
	if len(fired) != 2 || fired[1]["busy"] != running {
		t.Fatalf("wake.fired = %+v, want the second fire marked busy with %s", fired, running)
	}
	if row, _ := c.Store.GetWake(wake.ID); row.At != store.Stamp(fire.Add(4*time.Minute)) {
		t.Fatalf("the busy fire left the watch at %s", row.At)
	}

	c.mu.Lock()
	c.live = nil
	c.mu.Unlock()
	hands.set(fire.Add(4*time.Minute + 10*time.Second))
	c.Tick(context.Background(), hands.now())
	c.Wait()
	if verdicts := events(t, c, EventWatchJudged); len(verdicts) != 2 {
		t.Errorf("the fire after the watcher ended was not judged: %+v", verdicts)
	}
}
