package prompts

import (
	"strings"
	"testing"

	promptfiles "errata-agent/prompts"
)

func TestTheWorkerIsNotToldAboutTheMeter(t *testing.T) {
	for _, gone := range []string{
		"<meter/>", "the meter", "the owner's spending limit for this work has been reached",
	} {
		if strings.Contains(promptfiles.Agent, gone) {
			t.Errorf("agent.md still says %q", gone)
		}
	}
}

func TestTheWorkerIsNotToldItWillBeStoppedByCount(t *testing.T) {
	for _, gone := range []string{
		"Two in a row and you will be", "the step is stopped\nas looped",
		"three times running, and the step is stopped",
	} {
		if strings.Contains(promptfiles.Agent, gone) {
			t.Errorf("agent.md still says %q", gone)
		}
	}
}

func TestTheWorkerIsNotToldSomethingReadsItsFinish(t *testing.T) {
	for _, gone := range []string{"landing check", "second opinion", "the seats above"} {
		if strings.Contains(strings.ToLower(promptfiles.Agent), strings.ToLower(gone)) {
			t.Errorf("agent.md still says %q", gone)
		}
	}

	if !strings.Contains(promptfiles.Agent,
		"Stopping parks you. Your words go to that seat as your report so far.") {
		t.Error("agent.md does not tell a worker that stopping parks it")
	}
	if !strings.Contains(promptfiles.Agent, "When a `<worker>` block is marked `parked`:") {
		t.Error("agent.md does not tell the loop what a parked worker is")
	}
}
