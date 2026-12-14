package store

import (
	"testing"

	"errata-agent/internal/turnlog"
)

func modelTurn(in, out, cached int, ms int64) turnlog.Turn {
	return turnlog.Turn{
		Kind: turnlog.KindModel, Seat: turnlog.SeatWorker, DurationMs: ms,
		Usage: map[string]any{
			"InputTokens": in, "OutputTokens": out, "CacheReadTokens": cached,
		},
	}
}

func TestATurnIsCountedTheWayTheLogWasRead(t *testing.T) {
	cases := []struct {
		name string
		turn turnlog.Turn
		want Usage
	}{
		{"a model call", modelTurn(10, 3, 2, 40),
			Usage{ModelCalls: 1, InputTokens: 10, OutputTokens: 3, CacheReadTokens: 2, WallMs: 40}},
		{"a tool call", turnlog.Turn{Kind: turnlog.KindTool, Seat: turnlog.SeatWorker},
			Usage{ToolCalls: 1}},
		{"a browser action", turnlog.Turn{Kind: turnlog.KindAction, Seat: turnlog.SeatWorker},
			Usage{Actions: 1}},
		{"a turn by a role this agent no longer has", turnlog.Turn{Kind: turnlog.KindModel, Seat: "reviewer"},
			Usage{ModelCalls: 1}},

		{"an amendment", turnlog.Turn{Kind: turnlog.KindAmend, Seat: turnlog.SeatWorker},
			Usage{ModelCalls: 1}},
	}
	for _, c := range cases {
		if got := UsageOfTurn(c.turn); got != c.want {
			t.Errorf("%s = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestStepUsageAccumulates(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("read the report", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "read", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := s.AddStepUsage(step.ID, UsageOfTurn(modelTurn(10, 3, 2, 40))); err != nil {
			t.Fatal(err)
		}
	}
	after, err := s.GetStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := Usage{ModelCalls: 3, InputTokens: 30, OutputTokens: 9, CacheReadTokens: 6, WallMs: 120}
	if after.Usage != want {
		t.Errorf("usage = %+v, want %+v", after.Usage, want)
	}

	if got, err := s.TaskTokens(task.ID); err != nil || got != 39 {
		t.Errorf("task tokens = %d (%v), want 39", got, err)
	}
}

func TestTokensCountsCachedReadsOnce(t *testing.T) {

	u := Usage{InputTokens: 100000, OutputTokens: 500, CacheReadTokens: 99000}
	if got := u.Tokens(); got != 100500 {
		t.Errorf("Tokens() = %d, want 100500", got)
	}
	if got := (Usage{InputTokens: 1000, OutputTokens: 200}).Tokens(); got != 1200 {
		t.Errorf("Tokens() = %d, want 1200", got)
	}
}
