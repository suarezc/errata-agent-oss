package server

import (
	"errata-agent/internal/turnlog"
	"net/http"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const pinnedNow = "2026-09-08T17:25:00-04:00"

func TestAServerWithNeitherVariableIsInRealTime(t *testing.T) {
	clock, err := clockFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if clock != nil {
		t.Fatalf("a clock was made for a server nobody pinned: %+v", clock)
	}

	status := clock.Status()
	if status["pinned"] != false || status["trial"] != false {
		t.Errorf("status = %+v", status)
	}
	if _, err := time.Parse(time.RFC3339, status["now"].(string)); err != nil {
		t.Errorf("now = %v", status["now"])
	}
	if line := clock.Line(); line != "" {
		t.Errorf("the banner said %q about a real clock", line)
	}
}

func TestErrataAgentNowPinsTheClockAndTheProcessWithIt(t *testing.T) {
	t.Setenv(EnvNow, pinnedNow)
	clock, err := clockFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if clock == nil {
		t.Fatal("no clock was made")
	}
	want, _ := time.Parse(time.RFC3339, pinnedNow)
	if drift := clock.Now().Sub(want); drift < 0 || drift > time.Second {
		t.Fatalf("now = %s, want %s", clock.Now(), want)
	}

	first := clock.Now()
	time.Sleep(50 * time.Millisecond)
	moved := clock.Now().Sub(first)
	if moved < 40*time.Millisecond || moved > 5*time.Second {
		t.Errorf("the pinned clock moved %s over 50ms", moved)
	}

	realPrompts, realStore, realLog := prompts.Now, store.Now, turnlog.Now
	t.Cleanup(func() { prompts.Now, store.Now, turnlog.Now = realPrompts, realStore, realLog })
	clock.pin(clock.Now)
	for name, now := range map[string]func() time.Time{
		"prompts.Now": prompts.Now, "store.Now": store.Now, "turnlog.Now": turnlog.Now,
	} {
		if drift := now().Sub(want); drift < 0 || drift > time.Second {
			t.Errorf("%s = %s, want %s", name, now(), want)
		}
	}

	if line := clock.Line(); !strings.Contains(line, "THE CLOCK IS PINNED") ||
		!strings.Contains(line, EnvNow) {
		t.Errorf("the banner said %q", line)
	}
}

func TestAnUnreadableErrataAgentNowRefusesToStart(t *testing.T) {
	t.Setenv(EnvNow, "next tuesday")
	if _, err := clockFromEnv(); err == nil {
		t.Fatal("a server started on a time nobody can read")
	}
}

func TestTheTrialVariableAloneMakesAClockATaskMayMove(t *testing.T) {
	t.Setenv(EnvTrial, "1")
	clock, err := clockFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if clock == nil || !clock.Trial() {
		t.Fatalf("clock = %+v", clock)
	}
	if line := clock.Line(); !strings.Contains(line, EnvTrial) {
		t.Errorf("the banner said %q", line)
	}
}

func TestTheStatusSaysWhatTimeTheServerThinksItIs(t *testing.T) {
	c := newClient(t)
	var status map[string]any
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	clock, ok := status["clock"].(map[string]any)
	if !ok {
		t.Fatalf("status has no clock: %+v", status)
	}
	if clock["pinned"] != false {
		t.Errorf("an ordinary server says it is pinned: %+v", clock)
	}

	pinned := newClient(t)
	at, _ := time.Parse(time.RFC3339, pinnedNow)
	pinned.server.ctx.Clock = &Clock{at: at, trial: true, fromEnv: pinnedNow}
	pinned.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	clock = status["clock"].(map[string]any)
	if clock["pinned"] != true || clock["trial"] != true {
		t.Errorf("a pinned server says %+v", clock)
	}
	if clock["now"] != at.UTC().Format(time.RFC3339) {
		t.Errorf("now = %v, want %s", clock["now"], at.UTC().Format(time.RFC3339))
	}
}

func TestATaskCarriesItsOwnNowOnlyOnATrialServer(t *testing.T) {
	c := newClient(t,

		model.MockRule{When: workerMarker, Unless: `"status":"set"`,
			Call: model.Calls(schema.WakeTool, `{
"kind": "exact", "at": "2026-09-08T18:00:00-04:00", "every": null,
"threshold": 0, "prompt": "say the roast goes in", "trigger": null,
"task": null}`)},
		model.MockRule{When: workerMarker, Reply: "The 6pm message is on the clock."},
	)

	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": "text me at 6pm saying the roast goes in", "now": pinnedNow,
	}, http.StatusBadRequest, nil)

	at, _ := time.Parse(time.RFC3339, pinnedNow)
	c.server.ctx.Clock = &Clock{at: time.Now(), trial: true}
	c.core.Now = c.server.ctx.Clock.Now
	c.core.Runner.Now = c.server.ctx.Clock.Now
	realPrompts := prompts.Now
	t.Cleanup(func() { prompts.Now = realPrompts })
	prompts.Now = c.server.ctx.Clock.Now

	var task store.Task
	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": "text me at 6pm saying the roast goes in", "now": pinnedNow,
	}, http.StatusOK, &task)
	if drift := c.server.ctx.Clock.Now().Sub(at); drift < 0 || drift > time.Second {
		t.Fatalf("the task did not move the clock: %s", c.server.ctx.Clock.Now())
	}
	c.core.Wait()

	standing, err := c.store.StandingWakes()
	if err != nil {
		t.Fatal(err)
	}
	if len(standing) != 1 {
		t.Fatalf("wakes = %+v", standing)
	}
	if !strings.HasPrefix(standing[0].At, "2026-09-08T22:00:00") {
		t.Errorf("moment = %s", standing[0].At)
	}

	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": "text me", "now": "next tuesday",
	}, http.StatusBadRequest, nil)
}

func TestAPinnedClockRunsOnFromWhereItWasPinned(t *testing.T) {
	at, _ := time.Parse(time.RFC3339, pinnedNow)
	clock := &Clock{trial: true}
	clock.Set(at)

	first := clock.Now()
	time.Sleep(50 * time.Millisecond)
	moved := clock.Now().Sub(first)
	if moved < 40*time.Millisecond || moved > 5*time.Second {
		t.Errorf("50ms of wall moved the clock %s", moved)
	}
	if drift := first.Sub(at); drift < 0 || drift > time.Second {
		t.Errorf("the clock started at %s, want %s", first, at)
	}

	clock.Set(at)
	if drift := clock.Now().Sub(at); drift < 0 || drift > 50*time.Millisecond {
		t.Errorf("a re-pinned clock reads %s, want %s again", clock.Now(), at)
	}
}
