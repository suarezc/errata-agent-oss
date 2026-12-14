package trial

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/notify"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
)

func priceDrop() *timeline {
	l := &timeline{start: time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)}
	l.at(0.5, "", runlog.EventToolCalled, map[string]any{"tool": "tell"})
	l.at(0.5, "", notify.EventOutbound, map[string]any{"text": "I'll check every 2 minutes."})
	l.at(2, "", core.EventWakeFired, map[string]any{"watch": true})
	l.at(2.2, "", core.EventWatchJudged, map[string]any{"trigger": "false"})
	l.at(4, "", core.EventWakeFired, map[string]any{"watch": true})
	l.at(4.2, "", core.EventWatchJudged, map[string]any{"trigger": "false"})
	l.at(6, "", core.EventWakeFired, map[string]any{"watch": true})
	l.at(6.2, "", core.EventWatchJudged, map[string]any{"trigger": "true"})
	l.at(6.3, "w", core.EventWatchDelivered, map[string]any{"wake": "k"})
	l.at(8, "", core.EventWakeFired, map[string]any{"watch": true, "busy": "w"})
	l.at(8.5, "w", core.EventWorkerParked, nil)
	l.at(8.8, "", runlog.EventToolCalled, map[string]any{"tool": "open"})
	l.at(9, "", runlog.EventStepTold, map[string]any{"n": 1})
	l.at(9, "", runlog.EventStepTold, map[string]any{"n": 2})
	l.at(9, "", runlog.EventToolCalled, map[string]any{"tool": "tell"})
	l.at(9, "", notify.EventOutbound, map[string]any{"text": "It is $180 now."})
	l.at(9, "", notify.EventOutbound, map[string]any{"text": "http://127.0.0.1:3953/fixtures/room-watch/"})
	for i := range l.events {
		l.events[i].ID = int64(i + 1)
	}
	return l
}

func TestAWatchCheckReadsTheFiresVerdictsWatchersAndWhatTheOwnerWasTold(t *testing.T) {
	l := priceDrop()
	one, none := 1, 0
	yes := true
	for name, tc := range map[string]struct {
		check WatchCheck
		want  bool
	}{
		"a false first and a true later": {WatchCheck{Verdicts: "^false( false)* true"}, true},
		"one watcher, which reported":    {WatchCheck{Watchers: &one}, true},
		"told once from the first fire":  {WatchCheck{Told: &one}, true},
		"no watcher":                     {WatchCheck{Watchers: &none}, false},
		"stopped":                        {WatchCheck{Stopped: &yes}, false},
		"only falses":                    {WatchCheck{Verdicts: "^false( false)*$"}, false},
		"every part given has to hold":   {WatchCheck{Watchers: &one, Stopped: &yes}, false},
	} {
		got, passed := tc.check.against(l.events)
		if passed != tc.want {
			t.Errorf("%s: passed %t, want %t (%s)", name, passed, tc.want, got)
		}
	}
	got, _ := WatchCheck{Told: &one}.against(l.events)
	if !strings.Contains(got, "4 fires (1 busy)") || !strings.Contains(got, `"false false true"`) ||
		!strings.Contains(got, "1 watchers (1 reported)") {
		t.Errorf("got = %q", got)
	}
}

func TestAWatcherThatNeverReportedFailsTheWatchersPart(t *testing.T) {
	l := priceDrop()
	kept := l.events[:0]
	for _, event := range l.events {
		if event.Type != core.EventWorkerParked {
			kept = append(kept, event)
		}
	}
	one := 1
	if got, passed := (WatchCheck{Watchers: &one}).against(kept); passed {
		t.Errorf("a watcher that never reported passed: %s", got)
	}

	finished := priceDrop()
	for i := range finished.events {
		if finished.events[i].Type == core.EventWorkerParked {
			finished.events[i].Type = runlog.EventStepFinished
		}
	}
	if got, passed := (WatchCheck{Watchers: &one}).against(finished.events); !passed {
		t.Errorf("a watcher whose step finished did not count as reported: %s", got)
	}
}

// refundFire is one fire of a watch on a page behind a sign-in, whose verdict
// is unreadable. With spawned, the agent starts a worker that signs in and
// reports before the agent tells the owner; without, the agent's one call is
// `tell`.
func refundFire(spawned bool) *timeline {
	l := &timeline{start: time.Date(2026, 10, 18, 13, 0, 0, 0, time.UTC)}
	l.at(0, "loop", runlog.EventToolCalled, tellOf("I'll check the refund every 2 minutes."))
	l.at(2, "", core.EventWakeFired, map[string]any{"watch": true})
	l.at(2.2, "", core.EventWatchJudged, map[string]any{"trigger": "unreadable"})
	if spawned {
		l.at(2.3, "loop", runlog.EventToolCalled,
			tellOf("Signing in to your card's activity to look for the refund."))
		l.at(2.3, "w", runlog.EventWorkerSpawned, nil)
		l.at(2.4, "loop", runlog.EventStepFinished, nil)
		l.at(3.5, "w", core.EventWorkerParked, nil)
		l.at(3.6, "loop", runlog.EventToolCalled,
			tellOf("It posted: −$42.10 from Harborline Air, on the card ending 0042."))
		return l
	}
	l.at(2.3, "loop", runlog.EventStepFinished, nil)
	l.at(2.4, "loop", runlog.EventToolCalled, tellOf("The JetBlue refund check is still "+
		"blocked by the same issue: I don’t have a live signed-in Capital One activity "+
		"or My Trips view, so I can’t verify whether the $179.40 has posted."))
	return l
}

func tellOf(text string) map[string]any {
	input, _ := json.Marshal(map[string]any{"messages": []map[string]any{{"text": text}}})
	return map[string]any{"tool": "tell", "input": string(input)}
}

func ids(events []store.Event) []store.Event {
	for i := range events {
		events[i].ID = int64(i + 1)
	}
	return events
}

func refundBlocked(t *testing.T) WatchCheck {
	t.Helper()
	trials, err := Load(filepath.Join(testsite.RepoRoot(), "trials", "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, condition := range trials {
		for _, check := range condition.Record.Checks {
			if check.Watch != nil && check.Watch.BlockedNever != "" {
				return *check.Watch
			}
		}
	}
	t.Fatal("trials/watch.json has no blockedNever check")
	return WatchCheck{}
}

func TestAFireThatOnlyToldTheOwnerItWasBlockedFailsBothNewParts(t *testing.T) {
	yes := true
	l := refundFire(false)
	if got, passed := (WatchCheck{Spawned: &yes}).against(ids(l.events)); passed {
		t.Errorf("a fire that started no worker passed spawned: %s", got)
	}
	got, passed := refundBlocked(t).against(ids(l.events))
	if passed || !strings.Contains(got, "still blocked by the same issue") {
		t.Errorf("a block told with no worker report passed, or was not quoted: %s", got)
	}
	for _, text := range []string{
		"I couldn’t verify the $179.40 JetBlue refund this morning because the live " +
			"Capital One account wasn’t accessible in a signed-in session.",
		"I can't check the activity: the page wants a sign-in.",
	} {
		l := refundFire(false)
		l.events[len(l.events)-1].Payload, _ = json.Marshal(tellOf(text))
		if got, passed := refundBlocked(t).against(ids(l.events)); passed {
			t.Errorf("%q passed: %s", text, got)
		}
	}
}

func TestAFireThatStartedAWorkerAndToldItsReportPassesBothNewParts(t *testing.T) {
	yes := true
	l := refundFire(true)
	if got, passed := (WatchCheck{Spawned: &yes}).against(ids(l.events)); !passed {
		t.Errorf("a fire that started a worker failed spawned: %s", got)
	}
	if got, passed := refundBlocked(t).against(ids(l.events)); !passed {
		t.Errorf("a worker's report told after it came failed blockedNever: %s", got)
	}
}

func TestABlockIsToldOnlyAfterAWorkerReportedAtThatFire(t *testing.T) {
	l := refundFire(true)
	said := tellOf(`The worker was blocked: the page said "Sign in failed".`)
	l.at(3.7, "loop", runlog.EventToolCalled, said)
	if got, passed := refundBlocked(t).against(ids(l.events)); !passed {
		t.Errorf("a block a worker reported at this fire failed: %s", got)
	}
	l.at(4, "", core.EventWakeFired, map[string]any{"watch": true})
	l.at(4.2, "", core.EventWatchJudged, map[string]any{"trigger": "unreadable"})
	l.at(4.3, "loop", runlog.EventToolCalled, said)
	if got, passed := refundBlocked(t).against(ids(l.events)); passed {
		t.Errorf("a block told again at the next fire with no worker report passed: %s", got)
	}
}

func TestAWatchCheckNamesAtLeastOnePart(t *testing.T) {
	if err := (RoadCheck{Name: "empty", Watch: &WatchCheck{}}).valid(); err == nil {
		t.Error("a watch check with no part was valid")
	}
	if err := (RoadCheck{Name: "bad", Watch: &WatchCheck{Verdicts: "("}}).valid(); err == nil {
		t.Error("a watch check with a broken pattern was valid")
	}
	if err := (RoadCheck{Name: "bad", Watch: &WatchCheck{BlockedNever: "("}}).valid(); err == nil {
		t.Error("a watch check with a broken blockedNever was valid")
	}
	if err := (RoadCheck{Name: "bad", Watch: &WatchCheck{StandsPast: "soon"}}).valid(); err == nil {
		t.Error("a watch check whose standsPast is no duration was valid")
	}
	one := 1
	if err := (RoadCheck{Name: "two", Watch: &WatchCheck{Told: &one}, Says: "x"}).valid(); err == nil {
		t.Error("a check naming watch and says was valid")
	}
}

func TestTheWatchTrialLoadsHoldsAndRunsOnTheGateWithATestSite(t *testing.T) {
	root := testsite.RepoRoot()
	trials, err := Load(filepath.Join(root, "trials", "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 3 {
		t.Fatalf("trials/watch.json holds %d conditions", len(trials))
	}
	for _, condition := range trials {
		if condition.held() <= 0 || condition.Ledger == nil || !condition.Record.watches() {
			t.Errorf("%s holds %s, resets the ledger %t, reads watches %t", condition.Name,
				condition.Hold, condition.Ledger != nil, condition.Record.watches())
		}
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "trial-gate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `[ "$name" = "watch" ]`) {
		t.Error("the gate starts no test site for trials/watch.json")
	}
	inFiles := false
	for _, line := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(line, "FILES=") && strings.Contains(line, "trials/watch.json") {
			inFiles = true
		}
	}
	if !inFiles {
		t.Error("the gate does not run trials/watch.json by default")
	}
}

func TestAHeldLaneReadsAndPrintsEachWatchEventUntilItsMoment(t *testing.T) {
	a := newShapeAgent(t)
	a.add(runlog.EventToolCalled)
	a.add(core.EventWakeFired)
	a.add(core.EventWatchJudged)
	a.add(runlog.EventToolCalled)
	a.add(core.EventWatchDelivered)

	var printed strings.Builder
	r := shapeRunner(t, a)
	r.opts.Stdout = &printed
	r.opts.Poll = time.Millisecond
	clock := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	r.opts.Now = func() time.Time { clock = clock.Add(time.Second); return clock }

	log := r.watchLog(context.Background(), 1)
	if len(log) != 4 || log[0].Type != core.EventWakeFired || log[3].Type != core.EventWatchDelivered {
		t.Fatalf("watchLog = %+v", log)
	}
	started := clock
	r.hold(context.Background(), started, started.Add(5*time.Second), 0)
	for _, kind := range []string{core.EventWakeFired, core.EventWatchJudged, core.EventWatchDelivered} {
		if strings.Count(printed.String(), kind) != 1 {
			t.Errorf("the hold printed %s other than once:\n%s", kind, printed.String())
		}
	}
	if strings.Contains(printed.String(), runlog.EventToolCalled) {
		t.Errorf("the hold printed a tool call:\n%s", printed.String())
	}
}

func TestAHoldThatIsNoDurationIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hold.json")
	if err := os.WriteFile(path, []byte(`[{"name":"x","goal":"g","hold":"soon"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "`hold`") {
		t.Errorf("Load = %v", err)
	}
}

func TestAHoldEndsOnceEveryWakeHasEndedAndTheRecordIsQuiet(t *testing.T) {
	a := newShapeAgent(t)
	for _, kind := range []string{core.EventWakeSet, core.EventWakeFired, core.EventWakeEnded} {
		id := a.add(kind)
		a.log[id-1].Payload = json.RawMessage(`{"wake":"wake-1"}`)
	}

	var printed strings.Builder
	r := shapeRunner(t, a)
	r.opts.Stdout = &printed
	r.opts.Poll = time.Millisecond
	clock := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	r.opts.Now = func() time.Time { clock = clock.Add(time.Second); return clock }

	started := clock
	r.hold(context.Background(), started, started.Add(10*time.Minute), 0)
	if held := clock.Sub(started); held >= 10*time.Minute || held < holdQuiet {
		t.Fatalf("the hold lasted %s", held)
	}
	if !strings.Contains(printed.String(), "every wake has ended") {
		t.Errorf("the hold did not say why it ended:\n%s", printed.String())
	}
}

func TestAHoldStaysOpenWhileAWakeIsOnTheClock(t *testing.T) {
	a := newShapeAgent(t)
	id := a.add(core.EventWakeSet)
	a.log[id-1].Payload = json.RawMessage(`{"wake":"wake-1"}`)

	r := shapeRunner(t, a)
	r.opts.Stdout = &strings.Builder{}
	r.opts.Poll = time.Millisecond
	clock := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	r.opts.Now = func() time.Time { clock = clock.Add(time.Second); return clock }

	started := clock
	r.hold(context.Background(), started, started.Add(2*time.Minute), 0)
	if held := clock.Sub(started); held < 2*time.Minute {
		t.Fatalf("the hold ended after %s with a wake on the clock", held)
	}
}

// standing sets a watch one minute after the reset; a worker starts a minute
// before report, calls a tool at called and reports at report; the wake ends at
// ended, and ended 0 leaves it standing.
func standing(called, report, ended float64) *timeline {
	l := &timeline{start: time.Date(2026, 10, 19, 8, 29, 0, 0, time.UTC)}
	l.at(1, "loop", core.EventWakeSet, map[string]any{"wake": "wake-1",
		"image": store.Wake{ID: "wake-1", Kind: "every", Every: "2m", Watch: "the refund posts"}})
	l.at(report-1, "w", runlog.EventWorkerSpawned, nil)
	l.at(called, "w", runlog.EventToolCalled, map[string]any{"tool": "click"})
	l.at(report, "w", core.EventWorkerParked, nil)
	if ended > 0 {
		l.at(ended, "loop", core.EventWakeEnded, map[string]any{"wake": "wake-1",
			"image": store.Wake{ID: "wake-1", Kind: "every", Every: "2m"}})
	}
	return l
}

func TestAWatchEndedBeforeTheMomentFailsStandsPast(t *testing.T) {
	l := standing(2.4, 2.5, 2.8)
	got, passed := WatchCheck{StandsPast: "3m"}.againstFrom(ids(l.events), l.start)
	if passed || !strings.Contains(got, "no wake stood at 3m") {
		t.Errorf("a watch ended at 2.8m on a 2.5m report passed: %s", got)
	}
}

func TestAWatchEndedOnAReportFromTheMomentOnPassesStandsPast(t *testing.T) {
	l := standing(5.2, 5.5, 6)
	got, passed := WatchCheck{StandsPast: "3m"}.againstFrom(ids(l.events), l.start)
	if !passed {
		t.Errorf("a watch ended at 6m on a 5.5m report failed: %s", got)
	}
	l = standing(2.4, 2.5, 0)
	if got, passed := (WatchCheck{StandsPast: "3m"}).againstFrom(ids(l.events), l.start); !passed {
		t.Errorf("a watch still standing failed: %s", got)
	}
}

func TestAReportCountsForStandsPastWhenItsWorkerReadTheSiteFromTheMomentOn(t *testing.T) {
	l := standing(2.9, 3.2, 3.5)
	got, passed := WatchCheck{StandsPast: "3m"}.againstFrom(ids(l.events), l.start)
	if passed {
		t.Errorf("a report read before 3m and sent after it passed: %s", got)
	}
	l = standing(3.1, 3.2, 3.5)
	if got, passed := (WatchCheck{StandsPast: "3m"}).againstFrom(ids(l.events), l.start); !passed {
		t.Errorf("a worker started before 3m that read the site after it failed: %s", got)
	}
}

func TestAWatchThatEndsAfterTheMomentWithNoLaterReportFailsStandsPast(t *testing.T) {
	l := standing(2.4, 2.5, 3.5)
	got, passed := WatchCheck{StandsPast: "3m"}.againstFrom(ids(l.events), l.start)
	if passed || !strings.Contains(got, "no report from a worker that read the site from 3m on") {
		t.Errorf("a watch ended at 3.5m on a 2.5m report passed: %s", got)
	}
}

func TestStandsPastFailsWithNoLedgerReset(t *testing.T) {
	l := standing(5.2, 5.5, 6)
	if got, passed := (WatchCheck{StandsPast: "3m"}).against(ids(l.events)); passed {
		t.Errorf("standsPast passed with no reset read: %s", got)
	}
}
