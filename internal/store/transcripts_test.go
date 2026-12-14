package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/turnlog"
)

func logged(t *testing.T, s *Store, taskID, stepID string, turn turnlog.Turn) turnlog.Turn {
	t.Helper()
	path := turnlog.StepPath(taskID, stepID)
	written, err := turnlog.Appended(s.DataDir(), path, turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.IndexTurn(path, written); err != nil {
		t.Fatal(err)
	}
	return written
}

func TestATranscriptLineIsFoundByWhatWasSaidInIt(t *testing.T) {
	s := openTestStore(t)
	logged(t, s, "t1", "s1", turnlog.Turn{
		Kind: turnlog.KindModel, Seat: turnlog.SeatWorker,
		Prompt:   "the whole rendered window, mentioning kingfisher",
		RawReply: "The ferry to Vashon leaves at 4:15.",
	})
	logged(t, s, "t1", "s1", turnlog.Turn{
		Kind: turnlog.KindTool, Seat: turnlog.SeatWorker, ToolName: "open",
		ToolInput: `{"url":"https://wsdot.wa.gov/ferries"}`,
		ToolOutput: "Vashon Island sailings: 4:15 PM, 5:30 PM. " +
			"Fares are $6.10 for a walk-on passenger.",
	})
	hits, err := s.SearchTranscripts([]string{"vashon"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("the word is on two lines and the search found %d", len(hits))
	}
	for _, hit := range hits {
		if hit.TaskID != "t1" || hit.StepID != "s1" {
			t.Errorf("a hit says task %q step %q, want t1/s1", hit.TaskID, hit.StepID)
		}
		if hit.Log != "tasks/t1/steps/s1.jsonl" {
			t.Errorf("a hit's log is %q", hit.Log)
		}
		if hit.N == 0 || hit.At == "" {
			t.Errorf("a hit carries no address: n=%d at=%q", hit.N, hit.At)
		}
	}

	if hits, err := s.SearchTranscripts([]string{"fares"}, "", "", 0); err != nil ||
		len(hits) != 1 || hits[0].Tool != "open" {
		t.Errorf("the tool line is %v (%v), want one hit from `open`", hits, err)
	}
}

func TestTheRenderedPromptIsNeverIndexed(t *testing.T) {
	s := openTestStore(t)
	logged(t, s, "t2", "s2", turnlog.Turn{
		Kind: turnlog.KindModel, Seat: turnlog.SeatAgent,
		System:   "you are an agent, and the watchword is halyard",
		Prompt:   "<standing>…</standing> the watchword is halyard",
		RawReply: "Booked.",
	})
	hits, err := s.SearchTranscripts([]string{"halyard"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("the prompt is in the index: %d hits", len(hits))
	}
	if hits, err := s.SearchTranscripts([]string{"booked"}, "", "", 0); err != nil ||
		len(hits) != 1 {
		t.Errorf("the reply is not in the index: %v (%v)", hits, err)
	}
}

func TestOneLineIsCutToTheCapAndIndexedOnce(t *testing.T) {
	s := openTestStore(t)
	long := strings.Repeat("a page of boilerplate. ", 2000)
	written := logged(t, s, "t3", "s3", turnlog.Turn{
		Kind: turnlog.KindTool, Seat: turnlog.SeatWorker, ToolName: "open",
		ToolOutput: long + " anemometer",
	})
	if len(long) <= TranscriptTextCap {
		t.Fatal("the fixture is not longer than the cap")
	}
	hits, err := s.SearchTranscripts([]string{"boilerplate"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("%d hits, want 1", len(hits))
	}
	if len(hits[0].Text) > TranscriptTextCap+8 {
		t.Errorf("the row holds %d bytes, the cap is %d", len(hits[0].Text), TranscriptTextCap)
	}

	if found, _ := s.SearchTranscripts([]string{"anemometer"}, "", "", 0); len(found) != 0 {
		t.Errorf("the cut text is still searchable: %d hits", len(found))
	}

	if err := s.IndexTurn(turnlog.StepPath("t3", "s3"), written); err != nil {
		t.Fatal(err)
	}
	lines, err := s.TranscriptLines()
	if err != nil {
		t.Fatal(err)
	}
	if lines != 1 {
		t.Errorf("the same line is indexed %d times", lines)
	}
}

func TestASearchIsNarrowedToOneTaskOrOneStep(t *testing.T) {
	s := openTestStore(t)
	for _, where := range [][2]string{{"t4", "s4"}, {"t5", "s5"}} {
		logged(t, s, where[0], where[1], turnlog.Turn{
			Kind: turnlog.KindTool, Seat: turnlog.SeatWorker, ToolName: "search",
			ToolOutput: "the Tacoma Narrows toll is $6.75",
		})
	}
	all, err := s.SearchTranscripts([]string{"tacoma"}, "", "", 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("%d hits over both tasks (%v), want 2", len(all), err)
	}
	one, err := s.SearchTranscripts([]string{"tacoma"}, "t4", "", 0)
	if err != nil || len(one) != 1 || one[0].TaskID != "t4" {
		t.Fatalf("scoping to a task gave %v (%v)", one, err)
	}
	step, err := s.SearchTranscripts([]string{"tacoma"}, "", "s5", 0)
	if err != nil || len(step) != 1 || step[0].StepID != "s5" {
		t.Fatalf("scoping to a step gave %v (%v)", step, err)
	}
	if none, err := s.SearchTranscripts([]string{"tacoma"}, "t4", "s5", 0); err != nil ||
		len(none) != 0 {
		t.Errorf("a task and a step that do not go together gave %v (%v)", none, err)
	}
}

func TestTheBackfillReadsTheLogsAndSurvivesACorruptLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks", "t9", "steps", "s9.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"n":1,"at":"2026-09-01T10:00:00.000Z","kind":"model","role":"worker",` +
		`"raw_reply":"The permit office opens at nine."}` + "\n" +
		`{"n":2,"at":"2026-09-01T10` + "\n" +
		`{"n":3,"at":"2026-09-01T10:02:00.000Z","kind":"tool","role":"worker",` +
		`"tool_name":"open","tool_output":"Bring a proof of residency."}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	channel := filepath.Join(dir, "channel", "loop.jsonl")
	if err := os.MkdirAll(filepath.Dir(channel), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(channel, []byte(
		`{"n":1,"at":"2026-09-01T09:00:00.000Z","kind":"item","role":"agent",`+
			`"tool_output":"can you sort the permit"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	hits, err := s.SearchTranscripts([]string{"permit"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("the backfill found %d lines with the word, want 2 (the bad one "+
			"is between them)", len(hits))
	}
	if found, _ := s.SearchTranscripts([]string{"residency"}, "", "s9", 0); len(found) != 1 ||
		found[0].N != 3 {
		t.Errorf("the line after the bad one is not indexed at its own n: %v", found)
	}

	before, err := s.TranscriptLines()
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.BackfillTranscripts()
	if err != nil {
		t.Fatal(err)
	}
	if done.Skipped != 1 {
		t.Errorf("the backfill skipped %d lines, want the one that is not JSON", done.Skipped)
	}
	after, err := s.TranscriptLines()
	if err != nil {
		t.Fatal(err)
	}
	if before != after || after != 3 {
		t.Errorf("the table went from %d lines to %d, want 3 both times", before, after)
	}
}

func TestTheBackfillRunsOnceForARecord(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	marker, _, err := s.Setting(TranscriptIndexBuilt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(marker, TranscriptIndexVersion+" ") {
		t.Fatalf("the marker is %q, want this build's version", marker)
	}
	s.Close()
}
