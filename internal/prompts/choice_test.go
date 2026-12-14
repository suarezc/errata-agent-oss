package prompts

import (
	"strings"
	"testing"
)

func TestABrowserWorkerIsToldTwoThatFitIsAQuestion(t *testing.T) {
	system := AgentSystem()
	for _, want := range []string{
		"Where more than one thing fits and they differ on something the " +
			"owner weighs (price, terms, time), ask with them named. Don't " +
			"pick one for them.",
		"Where nothing between them is the owner's to weigh, pick and say why.",
	} {
		if !strings.Contains(unwrap(system), want) {
			t.Errorf("the worker is not told two that fit is a question (%q):\n%s",
				want, system)
		}
	}
}
