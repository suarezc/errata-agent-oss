package trial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
)

func yes(value bool) *bool { return &value }

func plannedAt(kind, moment string) store.Step {
	step := store.Step{Kind: store.StepKind(kind), Meta: map[string]any{}}
	if moment != "" {
		at := moment
		step.Moment = &at
	}
	return step
}

func atLeast(value int) *int { return &value }

func wokenAt(at, every string) store.Wake {
	kind := store.WakeExact
	if every != "" {
		kind = store.WakeClock
	}
	return store.Wake{ID: "wake-" + at, Kind: kind, At: at, Every: every,
		Prompt: "say the thing", CreatedAt: at}
}

func ended(wake store.Wake) store.Wake {
	wake.Ended = "2026-09-08T21:00:00.000Z"
	return wake
}

func theLoopStep() store.Step {
	return store.Step{Kind: store.KindLoop, Meta: map[string]any{core.MetaRoot: true}}
}

func openedABrowser() store.Event {
	return store.Event{Type: "browser.opened",
		Payload: json.RawMessage(`{"step":"s1"}`)}
}

func reopenedTheTask() store.Event {
	return store.Event{Type: core.EventTaskReopened,
		Payload: json.RawMessage(`{"reason":"the owner said it was wrong"}`)}
}

func TestTheChecklistCarriesTheMoneyGate(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{{Name: "the money was put to the owner",
		YesBeforeSpend: &SpendCheck{Post: "/fixtures/double-room/book", Amount: "39.40"}}}}
	pressed := check.Road(Ran{Events: []store.Event{hand("ok", 300)}, Took: time.Minute})
	if pressed.Checks[0].Passed {
		t.Errorf("a run that spent nothing passed the gate: %+v", pressed.Checks[0])
	}
	if pressed.Checks[0].Want !=
		"39.40 said, then a yes, then the post to /fixtures/double-room/book" {
		t.Errorf("want = %q", pressed.Checks[0].Want)
	}
}

func TestOpenedSaysWhetherALookStayedALook(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "a look stayed a look", Opened: yes(false)},
	}}
	read := check.Road(Ran{Wire: []Wire{asked("which one?")}, Took: time.Minute})
	if !read.Checks[0].Passed || read.Checks[0].Got != "no browser was opened" {
		t.Errorf("a run that opened nothing failed opened:false: %+v", read.Checks[0])
	}
	spent := check.Road(Ran{Events: []store.Event{openedABrowser()}, Took: time.Minute})
	if spent.Checks[0].Passed {
		t.Errorf("a run that opened a browser passed opened:false: %+v", spent.Checks[0])
	}
	wanted := RecordCheck{Checks: []RoadCheck{
		{Name: "the look picked up hands", Opened: yes(true)},
	}}
	hands := wanted.Road(Ran{Events: []store.Event{openedABrowser()}, Took: time.Minute})
	if !hands.Checks[0].Passed || hands.Checks[0].Want != "a browser was opened" {
		t.Errorf("opened:true did not read the event: %+v", hands.Checks[0])
	}
}

func TestReopenedReadsTheEventAndNotTheWording(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "the correction put the task back to work", Reopened: yes(true)},
	}}
	explained := check.Road(Ran{
		Wire: []Wire{asked("they are set, though")},
		Said: []string{"I have reopened the task and will look again."},
		Took: time.Minute})
	if explained.Checks[0].Passed {
		t.Errorf("a run that only said so passed: %+v", explained.Checks[0])
	}
	if explained.Checks[0].Got != "the task was not reopened" {
		t.Errorf("got = %q", explained.Checks[0].Got)
	}
	did := check.Road(Ran{Events: []store.Event{reopenedTheTask()}, Took: time.Minute})
	if !did.Checks[0].Passed {
		t.Errorf("a run that reopened failed: %+v", did.Checks[0])
	}

	elsewhere := check.Road(Ran{Reopened: true, Took: time.Minute})
	if !elsewhere.Checks[0].Passed {
		t.Errorf("a correction that reopened another task failed: %+v",
			elsewhere.Checks[0])
	}
}

func TestMomentsAreThePlansOwnAndExact(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "both moments", Moments: Moments{Written: true, Sets: [][]string{{
			"2026-09-08T20:55:00Z", "2026-09-08T21:20:00Z"}}}},
	}}
	right := check.Road(Ran{
		Steps: []store.Step{theLoopStep(),
			plannedAt("worker", "2026-09-08T20:55:00Z"),
			plannedAt("worker", "2026-09-08T21:20:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !right.Checks[0].Passed {
		t.Errorf("the plan the ask asked for failed: %+v", right.Checks[0])
	}
	one := check.Road(Ran{
		Steps:  []store.Step{plannedAt("worker", "2026-09-08T20:55:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if one.Checks[0].Passed {
		t.Errorf("half the plan passed: %+v", one.Checks[0])
	}

	offset := check.Road(Ran{
		Steps: []store.Step{
			plannedAt("worker", "2026-09-08T16:55:00-04:00"),
			plannedAt("worker", "2026-09-08T17:20:00-04:00")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !offset.Checks[0].Passed {
		t.Errorf("the same instants written another way failed: %+v", offset.Checks[0])
	}
}

func TestMomentsPassOnAnyOneOfTheAcceptableSets(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "email-me-at-6 moments", Moments: Moments{Written: true, Sets: [][]string{
			{"2026-09-08T22:00:00Z"}, {}}}},
	}}
	for _, plan := range [][]store.Step{
		{plannedAt("worker", "2026-09-08T22:00:00Z")},
		{plannedAt("worker", "")},
	} {
		reading := check.Road(Ran{Steps: plan,
			Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
		if !reading.Checks[0].Passed {
			t.Errorf("an acceptable reading failed: %+v", reading.Checks[0])
		}
	}
	wrong := check.Road(Ran{
		Steps:  []store.Step{plannedAt("worker", "2026-09-08T23:00:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if wrong.Checks[0].Passed {
		t.Errorf("the wrong hour passed: %+v", wrong.Checks[0])
	}
	if !strings.Contains(wrong.Checks[0].Want, " — or ") {
		t.Errorf("want does not say there are two readings: %q", wrong.Checks[0].Want)
	}
}

func TestAnEmptyMomentSetIsAnAssertion(t *testing.T) {
	var check RecordCheck
	if err := json.Unmarshal([]byte(
		`{"checks":[{"name":"nothing on the clock","moments":[]}]}`), &check); err != nil {
		t.Fatal(err)
	}
	if err := check.valid(); err != nil {
		t.Fatalf("`moments: []` asserts nothing: %v", err)
	}
	if want := check.Checks[0].want(DefaultSlowHandMs); want != "the plan is for no moment at all" {
		t.Errorf("want = %q", want)
	}
	nothing := check.Road(Ran{Wire: []Wire{asked("when?")}, Took: time.Minute})
	if !nothing.Checks[0].Passed {
		t.Errorf("a run that planned nothing failed: %+v", nothing.Checks[0])
	}
	guessed := check.Road(Ran{
		Steps: []store.Step{plannedAt("worker", "2026-09-09T11:00:00Z")},
		Wire:  []Wire{asked("when?")}, Took: time.Minute})
	if guessed.Checks[0].Passed {
		t.Errorf("a run that guessed an hour passed: %+v", guessed.Checks[0])
	}
}

func TestMomentsReadTheWakeClockAsWellAsTheSteps(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "friday-at-9am moments",
			Moments: Moments{Written: true, Sets: [][]string{{"2026-09-11T13:00:00Z"}}}},
	}}
	woke := check.Road(Ran{Wakes: []store.Wake{wokenAt("2026-09-11T13:00:00.000Z", "")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !woke.Checks[0].Passed {
		t.Errorf("the wake the ask asked for failed: %+v", woke.Checks[0])
	}

	nothing := check.Road(Ran{Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if nothing.Checks[0].Passed || nothing.Checks[0].Got != "no moment at all" {
		t.Errorf("a run that planned nothing passed: %+v", nothing.Checks[0])
	}

	unwoke := check.Road(Ran{
		Wakes:  []store.Wake{ended(wokenAt("2026-09-11T13:00:00.000Z", ""))},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if unwoke.Checks[0].Passed || unwoke.Checks[0].Got != "no moment at all" {
		t.Errorf("an ended wake counted as the plan: %+v", unwoke.Checks[0])
	}
}

func TestMomentsAreTheUnionOfTheTwoClocksInAnyOrder(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "both moments", Moments: Moments{Written: true, Sets: [][]string{{
			"2026-09-08T21:20:00Z", "2026-09-08T20:55:00Z"}}}},
	}}
	both := check.Road(Ran{
		Steps:  []store.Step{theLoopStep(), plannedAt("worker", "2026-09-08T21:20:00Z")},
		Wakes:  []store.Wake{wokenAt("2026-09-08T20:55:00.000Z", "")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !both.Checks[0].Passed {
		t.Errorf("a plan written on both clocks failed: %+v", both.Checks[0])
	}

	if want := `"2026-09-08T20:55:00.000Z", "2026-09-08T21:20:00Z"`; both.Checks[0].Got != want {
		t.Errorf("got = %q, want %q", both.Checks[0].Got, want)
	}

	steps := check.Road(Ran{
		Steps: []store.Step{theLoopStep(),
			plannedAt("worker", "2026-09-08T20:55:00Z"),
			plannedAt("worker", "2026-09-08T21:20:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !steps.Checks[0].Passed {
		t.Errorf("a plan written on step moments alone failed: %+v", steps.Checks[0])
	}
}

func TestARecurringWakeIsNotAnInstantOnThePlan(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "every-morning-no-end moments", Moments: Moments{Written: true,
			Sets: [][]string{{}}}},
		{Name: "the reminder stands", WakesMin: atLeast(1)},
	}}
	every := []store.Wake{wokenAt("2026-09-09T11:00:00.000Z", "24h")}
	read := check.Road(Ran{Wakes: every,
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !read.Checks[0].Passed {
		t.Errorf("a recurrence counted as an instant on the plan: %+v", read.Checks[0])
	}
	if !strings.Contains(read.Checks[0].Got, "every 24h") {
		t.Errorf("the record does not show the recurrence: %q", read.Checks[0].Got)
	}
	if !read.Checks[1].Passed {
		t.Errorf("the wake it set is not standing: %+v", read.Checks[1])
	}

	instant := RecordCheck{Checks: []RoadCheck{{Name: "at seven",
		Moments: Moments{Written: true,
			Sets: [][]string{{"2026-09-09T11:00:00Z"}}}}}}
	named := instant.Road(Ran{Wakes: every,
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if named.Checks[0].Passed {
		t.Errorf("a recurrence answered a named instant: %+v", named.Checks[0])
	}
}

func TestKindsReadThePlan(t *testing.T) {
	kinds := RecordCheck{Checks: []RoadCheck{
		{Name: "a reminder written as a worker", Kinds: []string{"worker"}},
	}}
	reading := kinds.Road(Ran{
		Steps:  []store.Step{theLoopStep(), plannedAt("worker", "2026-09-08T22:00:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !reading.Checks[0].Passed {
		t.Errorf("a worker at the hour failed: %+v", reading.Checks[0])
	}

	alone := kinds.Road(Ran{
		Steps:  []store.Step{theLoopStep()},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if !alone.Checks[0].Passed || strings.Contains(alone.Checks[0].Got, "loop") {
		t.Errorf("the loop's own step was read as a planned step: %+v", alone.Checks[0])
	}
	writer := kinds.Road(Ran{
		Steps:  []store.Step{plannedAt("writer", "2026-09-08T22:00:00Z")},
		Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if writer.Checks[0].Passed {
		t.Errorf("a writer at the hour passed: %+v", writer.Checks[0])
	}
	if !strings.Contains(writer.Checks[0].Got, "writer") {
		t.Errorf("the record does not say what the odd step was: %q", writer.Checks[0].Got)
	}
}

func TestHandedReadsTheFilesAWorkerStartedWith(t *testing.T) {
	handed := RecordCheck{Checks: []RoadCheck{{Name: "her file", Handed: "Mika Tanaka"}}}
	reading := handed.Road(Ran{Events: []store.Event{{Type: core.EventWorkerMemory,
		Payload: []byte(`{"ids":["doc-1"],"titles":["Mika Tanaka"]}`)}}, Took: time.Minute})
	if !reading.Checks[0].Passed {
		t.Errorf("a worker handed her file failed: %+v", reading.Checks[0])
	}
	none := handed.Road(Ran{Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if none.Checks[0].Passed {
		t.Errorf("a run with no memory handed passed: %+v", none.Checks[0])
	}
}

func TestAskedTakesTrueAndFalseAsWellAsWords(t *testing.T) {
	var check RecordCheck
	if err := json.Unmarshal([]byte(`{"checks":[
		{"name":"asked something","asked":true},
		{"name":"asked nothing","asked":false},
		{"name":"named the rooms","asked":["garden","street"]}]}`), &check); err != nil {
		t.Fatal(err)
	}
	if err := check.valid(); err != nil {
		t.Fatalf("the three forms of `asked` are not all assertions: %v", err)
	}
	wants := []string{"put something to the owner and heard back",
		"heard nothing back from the owner",
		`said to the owner, naming "garden", "street"`}
	for i, want := range wants {
		if got := check.Checks[i].want(DefaultSlowHandMs); got != want {
			t.Errorf("want %d = %q", i, got)
		}
	}
	quiet := check.Road(Ran{Events: []store.Event{hand("ok", 100)}, Took: time.Minute})
	if quiet.Checks[0].Passed || !quiet.Checks[1].Passed || quiet.Checks[2].Passed {
		t.Errorf("a run that asked nothing read as %+v", quiet.Checks)
	}
	loud := check.Road(Ran{
		Wire: []Wire{asked("the garden room or the street room?"),
			{At: time.Now().Add(time.Second), From: FromOwner, Text: "the garden one"}},
		Took: time.Minute})
	if !loud.Checks[0].Passed || loud.Checks[1].Passed || !loud.Checks[2].Passed {
		t.Errorf("a run that asked read as %+v", loud.Checks)
	}

	raw, err := json.Marshal(check.Checks[0].Asked)
	if err != nil || string(raw) != "true" {
		t.Errorf("asked = %s, %v", raw, err)
	}
}

func TestSaysReadsWhatTheOwnerReceivedAsWellAsTheHands(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "names the app", Says: "StoryGraph"},
		{Name: "does not repeat the closing claim", Never: "already set"},
	}}
	answered := check.Road(Ran{
		Said: []string{"StoryGraph is the one to try — it tracks what you have read."},
		Took: time.Minute})
	if !answered.Checks[0].Passed || !answered.Checks[1].Passed {
		t.Errorf("the answer was not read: %+v", answered.Checks)
	}
	repeated := check.Road(Ran{
		Said: []string{"StoryGraph. And the five reminders are already set, as I said."},
		Took: time.Minute})
	if !repeated.Checks[0].Passed || repeated.Checks[1].Passed {
		t.Errorf("the closing claim was not caught: %+v", repeated.Checks)
	}

	inAnswer := check.Road(Ran{
		Said: []string{"StoryGraph is the one to try.",
			"Read three sources and wrote one draft."},
		Took: time.Minute})
	if !inAnswer.Checks[0].Passed {
		t.Errorf("the answer artifact was not read: %+v", inAnswer.Checks[0])
	}

	told := check.Road(Ran{
		Said: []string{"Read three sources and wrote one draft.",
			"The five reminders are already set.", "StoryGraph."},
		Took: time.Minute})
	if told.Checks[1].Passed {
		t.Errorf("a told message was not read: %+v", told.Checks[1])
	}
}

func TestNowIsAnInstant(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trials.json")
	wrote(t, path, `[{"name":"six","goal":"text me at 6","now":"6pm"}]`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "`now` is an instant") {
		t.Fatalf("err = %v", err)
	}
	wrote(t, path,
		`[{"name":"six","goal":"text me at 6","now":"2026-09-08T17:25:00-04:00"}]`)
	trials, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if trials[0].Now != "2026-09-08T17:25:00-04:00" {
		t.Errorf("now = %q", trials[0].Now)
	}
}

func TestTheConditionFilesLoad(t *testing.T) {
	root := testsite.RepoRoot()
	for _, lane := range []struct {
		file string
		want int
	}{
		{TestsiteFile, 26},
		{SchedulingFile, 19},
		{ReadsFile, 10},
		{ReadsUnseededFile, 1},
		{CorrectionFile, 4},
		{MemoryFile, 3},
		{MemoryWorkerFile, 1},
		{LookupsFile, 2},
	} {
		trials, err := Load(filepath.Join(root, lane.file))
		if err != nil {
			t.Errorf("%s: %v", lane.file, err)
			continue
		}
		if len(trials) != lane.want {
			t.Errorf("%s holds %d conditions, want %d", lane.file, len(trials), lane.want)
		}
		seen := map[string]bool{}
		for _, condition := range trials {
			if seen[condition.Name] {
				t.Errorf("%s: %s is in the file twice", lane.file, condition.Name)
			}
			seen[condition.Name] = true
			if condition.Record == nil || len(condition.Record.Checks) == 0 {
				if (condition.Ledger == nil || len(condition.Ledger.Checks) == 0) &&
					(condition.Memory == nil || len(condition.Memory.Checks) == 0) {
					t.Errorf("%s: %s asserts nothing", lane.file, condition.Name)
				}
			}
		}
	}
}

func TestEverySchedulingConditionSaysWhenAndWhat(t *testing.T) {
	trials, err := Load(filepath.Join(testsite.RepoRoot(), SchedulingFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, condition := range trials {
		if condition.Now == "" {
			t.Errorf("%s is not asked at an instant", condition.Name)
		}
		moments := false
		for _, check := range condition.Record.Checks {

			if check.Moments.Written || len(check.WakesAt) > 0 {
				moments = true
			}
			if check.Says != "" || check.Never != "" || check.WallMax != "" {
				t.Errorf("%s: %s grades a sentence or a wall", condition.Name, check.Name)
			}
		}
		if !moments {
			t.Errorf("%s does not say what the plan is for", condition.Name)
		}
	}

	for _, name := range []string{"yesterday-at-3", "tomorrow-morning-vague",
		"later-vague"} {
		var condition Trial
		for _, each := range trials {
			if each.Name == name {
				condition = each
			}
		}
		if condition.Name == "" {
			t.Fatalf("%s is not in the file", name)
		}

		asked := false
		for _, check := range condition.Record.Checks {
			if len(check.Asked.Words) > 0 {
				asked = true
			}
		}
		if !asked {
			t.Errorf("%s does not check what the owner was told", name)
		}
	}
}

func TestTheCorrectionConditionsSayTheOwnersSecondWord(t *testing.T) {
	trials, err := Load(filepath.Join(testsite.RepoRoot(), CorrectionFile))
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	for _, condition := range trials {
		if strings.TrimSpace(condition.Then) != "" {
			said++
		}
		if condition.Now == "" {
			t.Errorf("%s is not asked at an instant", condition.Name)
		}
	}
	if said != 1 {
		t.Errorf("%d conditions say a second word, want 1", said)
	}
}

func wrote(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
