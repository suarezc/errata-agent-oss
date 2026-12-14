package runner

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
)

func TestBrowserOpenReportsThatNoBrowserIsConfigured(t *testing.T) {
	ReportNoBrowser(true)
	t.Cleanup(func() { ReportNoBrowser(false) })

	s := scriptedStep(t, warmBrief, warmScript()...)
	caller := &Caller{Store: s.store, Models: s.runner.Models,
		LogPath: s.runner.logPathOf(s.step), StepID: s.step.ID}
	set := s.runner.tools(s.task.ID, s.step.ID)
	hands := s.runner.OpenHands(s.task, s.step, caller, set,
		s.runner.secretsFor(s.step.ID), prompts.AgentSystem(), schema.Worker)

	out, _, err := hands.Run(t.Context(), model.FunctionCall{ID: "c1", Name: schema.BrowserOpenTool,
		Arguments: json.RawMessage(`{"url":"https://supplier.example/order","why":"the order form"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Output != NoBrowserConfigured {
		t.Errorf("browser_open returned %q, want %q", out.Output, NoBrowserConfigured)
	}
	if opened := payloads(t, s.store, EventBrowserOpened); len(opened) != 0 {
		t.Errorf("a browser was opened: %v", opened)
	}
}
