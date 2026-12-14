package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func transcribed(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	write := func(taskID, stepID string, turn turnlog.Turn) {
		t.Helper()
		path := turnlog.StepPath(taskID, stepID)
		written, err := turnlog.Appended(db.DataDir(), path, turn)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.IndexTurn(path, written); err != nil {
			t.Fatal(err)
		}
	}
	write("t1", "s1", turnlog.Turn{
		Kind: turnlog.KindModel, Seat: turnlog.SeatWorker,
		Prompt:   "the whole rendered window",
		RawReply: "The Shinkansen to Kanazawa is the Kagayaki.",
	})
	write("t1", "s1", turnlog.Turn{
		Kind: turnlog.KindTool, Seat: turnlog.SeatWorker, ToolName: "open",
		ToolInput:  `{"url":"https://www.jrpass.com/kagayaki"}`,
		ToolOutput: "Kagayaki 505 departs Tokyo 06:16 and reaches Kanazawa 08:53.",
	})
	write("t1", "s2", turnlog.Turn{
		Kind: turnlog.KindAction, Seat: turnlog.SeatWorker, ToolName: "click",
		ToolInput:  "the seat map",
		ToolOutput: "the Kagayaki seat map opened on car 7",
	})
	write("t2", "s3", turnlog.Turn{
		Kind: turnlog.KindTool, Seat: turnlog.SeatWorker, ToolName: "search",
		ToolOutput: "nothing about trains here — this is the dentist",
	})
	return db
}

func transcripts(t *testing.T, out string) schema.SearchTranscriptsResult {
	t.Helper()
	var answer schema.SearchTranscriptsResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestASearchOfTheTranscriptsGivesTheAddressAndAnExcerpt(t *testing.T) {
	db := transcribed(t)
	out := SearchTheTranscripts(db, schema.SearchTranscriptsArgs{Query: "kagayaki"})
	answer := transcripts(t, out)
	if answer.Status != schema.StatusOK || answer.Found != 3 || answer.Shown != 3 {
		t.Fatalf("the answer is %q", out)
	}
	for _, want := range []schema.TranscriptLine{
		{Task: "t1", Step: "s1", N: 1, Kind: "model", Seat: "worker"},
		{Task: "t1", Step: "s1", N: 2, Kind: "tool", Seat: "worker", Tool: "open"},
		{Task: "t1", Step: "s2", N: 1, Kind: "action", Seat: "worker", Tool: "click"},
	} {
		carried := false
		for _, one := range answer.Lines {
			if one.Task == want.Task && one.Step == want.Step && one.N == want.N &&
				one.Kind == want.Kind && one.Seat == want.Seat && one.Tool == want.Tool {
				carried = true
			}
		}
		if !carried {
			t.Errorf("the answer does not carry %+v:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "Kagayaki 505 departs Tokyo") {
		t.Errorf("the answer does not carry the line it found:\n%s", out)
	}

	if strings.Contains(out, "dentist") {
		t.Errorf("an unrelated line came back:\n%s", out)
	}
}

func TestTheTranscriptSearchIsScopedAndSaysSo(t *testing.T) {
	db := transcribed(t)
	step := SearchTheTranscripts(db, schema.SearchTranscriptsArgs{
		Query: "kagayaki", StepID: "s2"})
	if scoped := transcripts(t, step); scoped.Step != "s2" || scoped.Found != 1 {
		t.Errorf("a step-scoped answer is %q", step)
	}
	if strings.Contains(step, `"step":"s1"`) || strings.Contains(step, "Shinkansen") {
		t.Errorf("a step-scoped search reached another step:\n%s", step)
	}
	task := transcripts(t, SearchTheTranscripts(db, schema.SearchTranscriptsArgs{
		Query: "dentist", TaskID: "t1"}))
	if task.Task != "t1" || task.Found != 0 || len(task.Lines) != 0 {
		t.Errorf("an empty scoped answer is %+v", task)
	}
}

func TestTheTranscriptSearchSaysHowManyItDidNotShow(t *testing.T) {
	db := transcribed(t)
	out := SearchTheTranscripts(db, schema.SearchTranscriptsArgs{
		Query: "kagayaki", Limit: 1})
	answer := transcripts(t, out)
	if answer.Status != schema.StatusCut || answer.Found != 3 || answer.Shown != 1 {
		t.Errorf("the count of what was not shown is missing:\n%s", out)
	}
	if len(answer.Lines) != 1 {
		t.Errorf("%d lines came back, want 1:\n%s", len(answer.Lines), out)
	}
}

func TestTheTranscriptSearchReadsItsOwnCall(t *testing.T) {
	db := transcribed(t)
	args, err := json.Marshal(schema.SearchTranscriptsArgs{Query: "kagayaki", StepID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	out := SearchTranscriptsCall(db, args)
	if answer := transcripts(t, out); len(answer.Lines) == 0 || answer.Lines[0].Step != "s1" {
		t.Errorf("the native call answered:\n%s", out)
	}
	if empty := transcripts(t, SearchTranscriptsCall(db,
		json.RawMessage(`{"query":"  "}`))); empty.Status != schema.StatusRefused ||
		empty.Reason != schema.ReasonNothingGiven {
		t.Errorf("an empty query answered %+v", empty)
	}
}

func TestTheSeatsRunTheTranscriptSearchByName(t *testing.T) {
	db := transcribed(t)
	set := &Set{Store: db, TaskID: "t1", Seat: schema.Worker}
	out, err := set.Call(t.Context(), schema.SearchTranscripts,
		json.RawMessage(`{"query":"kagayaki","task_id":"t1","step_id":null,"limit":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if answer := transcripts(t, out); answer.Task != "t1" || answer.Found != 3 {
		t.Errorf("a call through the set answered:\n%s", out)
	}
	if !schema.Seats(schema.Agent, schema.SearchTranscripts) ||
		!schema.Seats(schema.Worker, schema.SearchTranscripts) {
		t.Error("the two seats that hold `search_record` do not hold this")
	}
}
