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
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const verdictMarker = "Then call `verdict` once."

func verdictCall(trigger string, stop bool, why string) *model.MockCall {
	args, err := json.Marshal(prompts.VerdictArgs{Trigger: trigger, Stop: stop, Why: why,
		Read: []string{"http://site/fixtures/room/"}})
	if err != nil {
		panic(err)
	}
	return model.Calls(prompts.VerdictTool, string(args))
}

func TestTheVerdictStepReadsWithItsOwnToolsAndAnswersOnce(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base,
		model.MockRule{When: verdictMarker, Unless: "<call_output", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"hi","attach":null}]}`)},
		model.MockRule{When: verdictMarker, Unless: "SELECT", Times: 1,
			Call: model.Calls(schema.SQL, `{"query":"SELECT 1 AS one"}`)},
		model.MockRule{When: verdictMarker, Times: 1,
			Call: verdictCall(store.VerdictFalse, false, "the room is $240")})
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: base.Add(time.Minute), Every: "2m", Prompt: "Tell him.",
		Trigger: "the price is under $200", Watch: "the room price", Stop: "never"})
	if err != nil {
		t.Fatal(err)
	}

	verdict := c.judge(context.Background(), wake, base.Add(time.Minute))
	if verdict.Trigger != store.VerdictFalse || verdict.Stop ||
		verdict.Why != "the room is $240" || verdict.Calls != 3 || verdict.Tools != 1 {
		t.Fatalf("the verdict is %+v", verdict)
	}
	if len(verdict.Read) != 1 {
		t.Errorf("the verdict read %v", verdict.Read)
	}
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.WatchPath(wake.ID))
	if err != nil {
		t.Fatal(err)
	}
	models, ran := 0, []string{}
	for _, turn := range turns {
		if turn.Seat != turnlog.SeatVerdict {
			t.Errorf("a turn of the verdict step is logged as %q", turn.Seat)
		}
		switch turn.Kind {
		case turnlog.KindModel:
			models++
			if !strings.Contains(turn.Prompt, "the price is under $200") ||
				strings.Contains(turn.Prompt, "Tell him.") {
				t.Errorf("the verdict step was handed:\n%s", turn.Prompt)
			}
		case turnlog.KindTool:
			ran = append(ran, turn.ToolName)
		}
	}
	if models != 3 || strings.Join(ran, ",") != schema.SQL {
		t.Errorf("the verdict step logged %d model turns and ran %v", models, ran)
	}
	for _, completed := range events(t, c, runner.EventRequestCompleted) {
		if completed["role"] != string(model.SeatVerdict) {
			t.Errorf("a verdict call is recorded under %v", completed["role"])
		}
	}
	names := map[string]bool{}
	for _, def := range c.verdictDefs() {
		names[def.Name] = true
	}
	for _, never := range []string{schema.TellTool, schema.WriteTool, schema.SpawnTool,
		schema.BrowserOpenTool, schema.WakeTool, schema.Bash} {
		if names[never] {
			t.Errorf("the verdict step holds %s", never)
		}
	}
}

func TestAVerdictStepThatNeverAnswersIsUnreadable(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base, model.MockRule{When: verdictMarker,
		Call: verdictCall("maybe", false, "")})
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: base.Add(time.Minute), Every: "2m", Prompt: "Tell him.",
		Trigger: "the price is under $200", Watch: "the room price"})
	if err != nil {
		t.Fatal(err)
	}
	verdict := c.judge(context.Background(), wake, base.Add(time.Minute))
	if verdict.Trigger != store.VerdictUnreadable || verdict.Calls != VerdictCalls ||
		!strings.Contains(verdict.Why, "no verdict") {
		t.Fatalf("the verdict is %+v", verdict)
	}
}

func TestTheVerdictStepRunsAtTheVerdictSeatsEffort(t *testing.T) {
	t.Setenv(model.EnvEffort, "")
	t.Setenv(model.EnvVerdictModel, "gpt-5.6-luna")
	t.Setenv(model.EnvVerdictEffort, "low")
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base, model.MockRule{When: verdictMarker, Times: 1,
		Call: verdictCall(store.VerdictFalse, false, "the room is $240")})
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: base.Add(time.Minute), Every: "2m", Prompt: "Tell him.",
		Trigger: "the price is under $200", Watch: "the room price"})
	if err != nil {
		t.Fatal(err)
	}
	verdict := c.judge(context.Background(), wake, base.Add(time.Minute))
	if verdict.Trigger != store.VerdictFalse {
		t.Fatalf("the verdict is %+v", verdict)
	}
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.WatchPath(wake.ID))
	if err != nil || len(turns) != 1 {
		t.Fatalf("the verdict step logged %d turns (%v)", len(turns), err)
	}
	if effort, _ := turns[0].Params["effort"].(string); effort != "low" {
		t.Errorf("the verdict step ran at %q, want the verdict seat's own", effort)
	}
	if got := model.EffortFor(model.SeatAgent); got != model.DefaultEffort {
		t.Errorf("the agent's effort moved with it: %q", got)
	}
}
