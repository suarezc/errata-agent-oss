package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const pinnedLoopNow = "2026-09-09T12:00:00-04:00"

var momentStamps = regexp.MustCompile(`(?:at|as-of)="([A-Z][a-z]+day, [^"]*)"`)

func readLoopTurns(t *testing.T, c *client) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(c.store.DataDir(), turnlog.ChannelPath("loop"))
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func (c *client) pin(t *testing.T) {
	t.Helper()
	realPrompts, realStore := prompts.Now, store.Now
	t.Cleanup(func() { prompts.Now, store.Now = realPrompts, realStore })
	clock := &Clock{at: time.Now(), trial: true}
	c.server.ctx.Clock = clock
	c.core.Now = clock.Now
	c.core.Runner.Now = clock.Now
	clock.pin(clock.Now)
}

func TestAPinnedServerBuildsTheLoopsPromptOnItsOwnClock(t *testing.T) {
	c, _ := loopClient(t,
		model.MockRule{When: "hello", Reply: "Hello."},
		model.MockRule{When: "what day is it", Reply: "Wednesday the ninth."})
	c.pin(t)

	c.say("hello")
	c.core.Wait()

	beforeThePin := len(readLoopTurns(t, c))
	var status map[string]any
	c.do(http.MethodPut, "/clock",
		map[string]any{"now": pinnedLoopNow}, http.StatusOK, &status)

	prompts.Now = func() time.Time { return time.Date(1999, time.January, 1, 0, 0, 0, 0, time.UTC) }

	c.say("what day is it")
	c.core.Wait()

	turns := readLoopTurns(t, c)[beforeThePin:]
	stamped, today, last := 0, time.Now().Format("January 2, 2006"), ""
	for _, turn := range turns {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		found := momentStamps.FindAllStringSubmatch(turn.Prompt, -1)
		if len(found) == 0 {
			continue
		}

		stamped++
		last = found[len(found)-1][1]
		if strings.Contains(last, "1999") ||
			(today != "September 9, 2026" && strings.Contains(last, today)) {
			t.Errorf("the loop was told it is %q on a server pinned to %s",
				last, pinnedLoopNow)
		}
	}
	if stamped == 0 {
		t.Fatalf("no loop prompt carried a moment at all, of %d turns", len(turns))
	}
	if !strings.Contains(last, "September 9, 2026") {
		t.Errorf("after the pin the loop was told it is %q", last)
	}
}

var taskLines = regexp.MustCompile(`<task [^>]*opened="([^"]*)"`)

func TestAPinnedServerSchedulesAgainstItsOwnClock(t *testing.T) {
	const sixTomorrow = "2026-09-10T06:00:00-04:00"
	c, _ := loopClient(t,
		model.MockRule{
			When: "wake me at six", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.WakeTool, `{"kind":"exact",
			  "at":"`+sixTomorrow+`","every":null,"threshold":0,
			  "prompt":"say good morning","trigger":null,"task":null}`),
		},
		model.MockRule{When: "wake me at six", Reply: "I will wake you at six tomorrow."})
	c.pin(t)
	c.do(http.MethodPut, "/clock", map[string]any{"now": pinnedLoopNow}, http.StatusOK, nil)

	c.say("wake me at six tomorrow")
	c.core.Wait()

	tasks, err := c.store.ListTasks()
	if err != nil || len(tasks) == 0 {
		t.Fatalf("tasks = %v (%v)", tasks, err)
	}
	steps, err := c.store.ListSteps(tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {

		if !strings.HasPrefix(step.CreatedAt, "2026-09-09") {
			t.Errorf("step %s was created at %s", step.ID, step.CreatedAt)
		}
	}
	standing, err := c.store.StandingWakes()
	if err != nil {
		t.Fatal(err)
	}
	moment := ""
	if len(standing) == 1 {
		moment = standing[0].At
	}
	if !strings.HasPrefix(moment, "2026-09-10T10:00") {
		t.Errorf("the wake-up is for %q, and six tomorrow on the 9th is the 10th", moment)
	}
	if !strings.HasPrefix(tasks[0].CreatedAt, "2026-09-09") {
		t.Errorf("the span was opened at %s", tasks[0].CreatedAt)
	}

	var read schema.ReadResult
	if err := json.Unmarshal([]byte(tools.ReadRecord(c.store, tasks[0].ID, nil)),
		&read); err != nil {
		t.Fatal(err)
	}
	opened := taskLines.FindAllStringSubmatch(read.Text, -1)
	if len(opened) == 0 {
		t.Fatal("the task reads back with no `opened` on it")
	}
	for _, line := range opened {
		if !strings.Contains(line[1], "September 9, 2026") {
			t.Errorf("a task was opened %q on a server pinned to %s", line[1], pinnedLoopNow)
		}
	}
}

func TestALoopSpanCountsItsTurnsAndItsCostOnItsOwnStep(t *testing.T) {
	c, _ := loopClient(t,

		model.MockRule{
			When: "what is on at the museum", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"museum","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		model.MockRule{
			When: "what is on at the museum", Unless: "museum-again", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"museum-again","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		model.MockRule{When: "what is on at the museum", Reply: "Two shows this week."})

	c.say("what is on at the museum")
	c.core.Wait()

	var listing []store.Task
	c.do(http.MethodGet, "/tasks", nil, http.StatusOK, &listing)
	if len(listing) != 1 {
		t.Fatalf("the owner's page lists %d spans", len(listing))
	}
	var usage core.Usage
	c.do(http.MethodGet, "/tasks/"+listing[0].ID+"/usage", nil, http.StatusOK, &usage)

	turns := 0
	for _, turn := range readLoopTurns(t, c) {
		if turn.Kind == turnlog.KindModel {
			turns++
		}
	}
	if turns < 3 {
		t.Fatalf("the loop took %d model turns, and the script is three", turns)
	}
	if usage.Total.ModelCalls < turns {
		t.Errorf("/usage says %d calls in all, and the loop alone took %d",
			usage.Total.ModelCalls, turns)
	}
	if usage.Total.InputTokens == 0 || usage.Total.OutputTokens == 0 {
		t.Errorf("/usage says %d in and %d out",
			usage.Total.InputTokens, usage.Total.OutputTokens)
	}
	if cost := usage.CostUSD(); cost <= 0 {
		t.Errorf("/usage prices the span at $%.4f", cost)
	}

	step := core.StepUsage{}
	for _, row := range usage.Steps {
		if row.StepID != "" {
			step = row
		}
	}
	if step.ModelCalls != turns {
		t.Errorf("the span's step row = %+v, want %d calls", step, turns)
	}
	body, _ := json.MarshalIndent(usage, "  ", "  ")
	t.Logf("GET /tasks/%s/usage\n  %s\n  cost: $%.4f",
		listing[0].ID, body, usage.CostUSD())
}
