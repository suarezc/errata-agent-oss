package prompts

import (
	"strings"
	"testing"

	promptfiles "errata-agent/prompts"
)

func TestTheWorkerReadsARefusedPressOffThePagesOwnWords(t *testing.T) {
	worker := unwrap(promptfiles.Agent)
	for _, want := range []string{
		"Read the refusal off the page's own words: a captcha, a wall, a sign-in.",
		"`look` at the screenshot before you believe it.",
		"If you can't clear it from where you are, `ask`, carrying the " +
			"page's words verbatim.",
		"Never press a second time. Don't write a note instead of asking.",

		"Ask once, in ordinary words, with everything you need in the one question.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("agent.md no longer says %q", want)
		}
	}
}

func TestAnErrorThatLeavesTheTransactionAsItWasIsTriedAgainUnderTheSameYes(t *testing.T) {
	agent := unwrap(promptfiles.Agent)
	for _, want := range []string{
		"An error that changes the transaction is theirs to hear: a declined card, " +
			"a changed price, a changed cart.",
		"An error that leaves the transaction as it was, such as a checkout that " +
			"timed out or a selection that expired, is tried again under the same yes.",
		"The rebuilt page is the fresh quote: where it carries the facts they said " +
			"yes to, finish the press.",
		"A failure that repeats is theirs to hear.",
		"The report stops on an error that left the transaction as it was",
		"Before you stop on an error, read whether it changed the transaction.",
		"Rebuilding a checkout they said yes to is covered by that yes.",
	} {
		if !strings.Contains(agent, want) {
			t.Errorf("agent.md no longer says %q", want)
		}
	}
}
