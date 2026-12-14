package prompts

import (
	"strings"
	"testing"
	"time"
)

func TestAMessageCarriesTheMomentItArrivedInTheOwnersZone(t *testing.T) {
	arrived := time.Date(2026, 9, 17, 13, 4, 0, 0, time.UTC)
	const want = `<message at="Thursday, September 17, 2026, 9:04 AM EDT (UTC-04:00)">`

	item := LoopMessage("is the room still there?", "", "", "America/New_York", arrived)
	if !strings.HasPrefix(item, want+"\n") {
		t.Errorf("message = %q, want it to open %q", item, want)
	}
	if !strings.Contains(item, "\nis the room still there?\n</message>\n") {
		t.Errorf("message = %q, want the words whole inside the block", item)
	}

	moment := LoopMoment(InZone(arrived, "America/New_York").Format(MomentFormat), "x", "")
	if !strings.HasPrefix(moment, `<moment at="Thursday, September 17, 2026, 9:04 AM EDT (UTC-04:00)">`) {
		t.Errorf("moment = %q, want the message's own stamp format", moment)
	}

	ask := LoopAsk("book the flight", "America/New_York", arrived)
	if !strings.HasPrefix(ask, want+"\n") {
		t.Errorf("ask = %q, want it to open %q", ask, want)
	}

	bare := LoopMessage("hello", "", "", "", arrived)
	if !strings.HasPrefix(bare, `<message at="Thursday, September 17, 2026, 1:04 PM UTC (UTC+00:00)">`) {
		t.Errorf("message with no zone = %q", bare)
	}
}

func TestAMessageWithNoTimeIsNotStamped(t *testing.T) {
	item := LoopMessage("is the room still there?", "t1", "", "America/New_York", time.Time{})
	if !strings.HasPrefix(item, "<message>\n") {
		t.Errorf("message = %q, want an unstamped block", item)
	}
	if strings.Contains(item, "at=") {
		t.Errorf("message = %q, want no stamp on a zero time", item)
	}

	if !strings.Contains(item, `<under task="t1"/>`) {
		t.Errorf("message = %q, want the span it was typed under", item)
	}
	ask := LoopAsk("book the flight", "America/New_York", time.Time{})
	if !strings.HasPrefix(ask, "<message>\n") || strings.Contains(ask, "at=") {
		t.Errorf("ask = %q, want an unstamped block", ask)
	}
}

func TestAnAnswerCarriesTheMomentItWasProduced(t *testing.T) {
	produced := time.Date(2026, 9, 17, 13, 4, 0, 0, time.UTC)
	answer := LoopAnswer("the shop shuts at six", "America/New_York", produced)
	const want = `<answer at="Thursday, September 17, 2026, 9:04 AM EDT (UTC-04:00)">`
	if !strings.HasPrefix(answer, want+"\n") {
		t.Errorf("answer = %q, want it to open %q", answer, want)
	}
	if !strings.HasSuffix(answer, "\nthe shop shuts at six\n</answer>") {
		t.Errorf("answer = %q, want the answer whole inside the block", answer)
	}

	bare := LoopAnswer("the shop shuts at six", "America/New_York", time.Time{})
	if !strings.HasPrefix(bare, "<answer>\n") || strings.Contains(bare, "at=") {
		t.Errorf("answer = %q, want an unstamped block", bare)
	}
}

func TestAWorkerBriefNamesItsTask(t *testing.T) {
	brief := WorkerBrief("task-01M2TES6J0QK7X3N5R9T4V6W1Y", "plan Kyoto", "Find a hotel",
		"Two nights.")
	if !strings.Contains(brief, "This task's id: task-01M2TES6J0QK7X3N5R9T4V6W1Y\n</brief>") {
		t.Errorf("the brief does not name its task:\n%s", brief)
	}
}
