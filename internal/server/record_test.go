package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const failedBrief = "read the report and say what it means"

func silentScript() []model.MockRule {
	return []model.MockRule{
		{When: failedBrief, Reply: ""},
	}
}

func TestARunThatSaysNothingEndsAndSendsNothing(t *testing.T) {
	c := newClient(t, silentScript()...)
	task := c.ingest(failedBrief)
	closed := c.waitFor(task.ID, "the span to close on a turn that said nothing",
		func(th core.Thread) bool {
			return th.Task.Status == store.TaskClosed
		})
	if len(closed.Steps) != 1 || closed.Steps[0].Status != store.StepDone {
		t.Fatalf("steps = %+v", closed.Steps)
	}
	if n := countEvents(closed.Events, core.EventLoopSaid); n != 0 {
		t.Errorf("%s = %d over a run with no words in it", core.EventLoopSaid, n)
	}
	if n := countEvents(closed.Events, notify.EventOutbound); n != 0 {
		t.Errorf("%d messages went out over a run that said nothing", n)
	}

	for _, dead := range []string{core.EventReplanMade, core.EventRetryRefused} {
		if n := countEvents(closed.Events, dead); n != 0 {
			t.Errorf("%s = %d, want none", dead, n)
		}
	}

	models := 0
	for _, turn := range c.turns("/steps/" + closed.Steps[0].ID + "/turns") {
		if turn.Kind == turnlog.KindModel {
			models++
		}
	}
	if models != 1 {
		t.Errorf("model calls = %d, want the one that said nothing", models)
	}
}

func stepUsage(t *testing.T, c *client, taskID, stepID string) core.StepUsage {
	t.Helper()
	var usage core.Usage
	c.do(http.MethodGet, "/tasks/"+taskID+"/usage", nil, http.StatusOK, &usage)
	for _, row := range usage.Steps {
		if row.StepID == stepID {
			return row
		}
	}
	t.Fatalf("no usage row for step %s", stepID)
	return core.StepUsage{}
}

func TestTheUsageRollupAddsUp(t *testing.T) {
	c := newClient(t, spendScript()...)
	task := c.ingest(spendBrief)
	c.core.Wait()

	var usage core.Usage
	c.do(http.MethodGet, "/tasks/"+task.ID+"/usage", nil, http.StatusOK, &usage)

	if len(usage.Steps) != 2 {
		t.Fatalf("rows = %d, want the task's own log and the one step it opened "+
			"with", len(usage.Steps))
	}
	if usage.Steps[0].Kind != "orchestrator" {
		t.Errorf("the task's own row = %+v", usage.Steps[0])
	}
	if usage.Steps[1].StepID == "" || usage.Steps[1].ModelCalls == 0 {
		t.Errorf("the step's row = %+v", usage.Steps[1])
	}

	sum := core.StepUsage{}
	for _, row := range usage.Steps {
		sum.ModelCalls += row.ModelCalls
		sum.ToolCalls += row.ToolCalls
		sum.WallMs += row.WallMs
	}
	if usage.Total.ModelCalls != sum.ModelCalls || usage.Total.ToolCalls != sum.ToolCalls ||
		usage.Total.WallMs != sum.WallMs {
		t.Errorf("total = %+v, rows sum to %+v", usage.Total, sum)
	}

	models, tools := 0, 0
	for _, turn := range c.turns("/tasks/" + task.ID + "/turns") {
		switch turn.Kind {
		case turnlog.KindTool:
			tools++
		case turnlog.KindModel:
			models++
		}
	}
	if usage.Total.ModelCalls != models || usage.Total.ToolCalls != tools {
		t.Errorf("usage says %d model and %d tool calls; the logs hold %d and %d",
			usage.Total.ModelCalls, usage.Total.ToolCalls, models, tools)
	}

	if usage.Total.ToolCalls == 0 || usage.Total.ModelCalls == 0 {
		t.Errorf("usage = %+v", usage.Total)
	}

	if c.thread(task.ID).Usage.Total.ModelCalls != usage.Total.ModelCalls {
		t.Error("the thread's usage and the route's disagree")
	}
}

func TestFlaggingWritesAnEventAndMutatesNothing(t *testing.T) {
	c := newClient(t, spendScript()...)
	task := c.ingest(spendBrief)
	c.core.Wait()
	thread := c.thread(task.ID)
	step := thread.Steps[0]
	artifact := thread.Artifacts[0]

	c.do(http.MethodPost, "/steps/"+step.ID+"/flag",
		map[string]any{"reason": "it read the wrong column"}, http.StatusOK, nil)
	c.do(http.MethodPost, "/artifacts/"+artifact.ID+"/flag",
		map[string]any{"reason": "these figures are not in the source"}, http.StatusOK, nil)

	after := c.thread(task.ID)
	flags := []string{}
	for _, e := range after.Events {
		if e.Type == core.EventOwnerFlagged {
			flags = append(flags, string(e.Payload))
		}
	}
	if len(flags) != 2 {
		t.Fatalf("owner.flagged events = %d", len(flags))
	}
	var payload struct {
		Kind, ID, Reason string
	}
	if err := json.Unmarshal([]byte(flags[0]), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Kind != "step" || payload.ID != step.ID ||
		!strings.Contains(payload.Reason, "wrong column") {
		t.Errorf("flag = %+v", payload)
	}

	for i, before := range thread.Steps {
		if after.Steps[i].Status != before.Status || after.Steps[i].Summary != before.Summary {
			t.Errorf("step %s changed under a flag", before.ID)
		}
	}
	for i, before := range thread.Artifacts {
		if after.Artifacts[i].Body != before.Body {
			t.Errorf("artifact %s changed under a flag", before.ID)
		}
	}

	if message := c.errorFrom(http.MethodPost, "/steps/"+step.ID+"/flag",
		map[string]any{"reason": "  "}, http.StatusBadRequest); !strings.Contains(message, "reason") {
		t.Errorf("refusal = %q", message)
	}
	if code := record(c.server, newRequest(http.MethodPost, "/artifacts/a999/flag")).Code; code == http.StatusOK {
		t.Error("an artifact that does not exist was flagged")
	}
}
