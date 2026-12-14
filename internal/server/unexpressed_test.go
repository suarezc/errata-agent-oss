package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const shapeBrief = "read the report and say what the quarter looked like"

func TestWhatAModelCouldNotSayIsRecordedAndRolledUp(t *testing.T) {
	const note = "there is no status for a step that finished but should be run again later"
	c := newClient(t,
		model.MockRule{When: workerMarker,
			Reply: "Revenue was up and the margin was flat.\n" +
				"<unexpressed>" + note + "</unexpressed>"},
	)

	task := c.ingest(shapeBrief)
	thread := c.waitFor(task.ID, "the step to finish", func(th core.Thread) bool {
		return len(th.Steps) == 1 && th.Steps[0].Status == store.StepDone
	})
	step := thread.Steps[0]

	if step.Summary == "" {
		t.Errorf("the note changed how the step landed: %+v", step)
	}

	said := false
	for _, turn := range c.turns("/steps/" + step.ID + "/turns") {
		if turn.Kind == turnlog.KindModel && turn.Unexpressed == note {
			said = true
		}
	}
	if !said {
		t.Error("the note is not on any turn line of the step")
	}

	var rollup struct {
		Total     int `json:"total"`
		Functions []struct {
			Function string `json:"function"`
			Count    int    `json:"count"`
			Notes    []struct {
				Text   string `json:"text"`
				Role   string `json:"role"`
				TaskID string `json:"taskId"`
				StepID string `json:"stepId"`
			} `json:"notes"`
		} `json:"functions"`
	}
	c.do(http.MethodGet, "/unexpressed", nil, http.StatusOK, &rollup)
	if rollup.Total != 1 || len(rollup.Functions) != 1 {
		t.Fatalf("rollup = %+v", rollup)
	}
	group := rollup.Functions[0]
	if group.Function != parse.ShapeReply || group.Count != 1 {
		t.Errorf("group = %+v, want one note against the reply it was said in", group)
	}
	if len(group.Notes) != 1 || group.Notes[0].Text != note {
		t.Fatalf("notes = %+v", group.Notes)
	}
	if group.Notes[0].TaskID != task.ID || group.Notes[0].StepID != step.ID {
		t.Errorf("the note does not say where it was said: %+v", group.Notes[0])
	}
	if group.Notes[0].Role == "" {
		t.Error("the note does not say who said it")
	}
}

func TestNothingUnexpressedIsAnEmptyRollup(t *testing.T) {
	c := newClient(t)
	var rollup struct {
		Total     int              `json:"total"`
		Functions []map[string]any `json:"functions"`
	}
	c.do(http.MethodGet, "/unexpressed", nil, http.StatusOK, &rollup)
	if rollup.Total != 0 || len(rollup.Functions) != 0 {
		t.Errorf("rollup = %+v", rollup)
	}
}

func TestTheRollupTakesTheToken(t *testing.T) {
	c := newClient(t)
	rec := record(c.server, authless(http.MethodGet, "/unexpressed"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /unexpressed with no token = %d: %s", rec.Code,
			strings.TrimSpace(rec.Body.String()))
	}
}
