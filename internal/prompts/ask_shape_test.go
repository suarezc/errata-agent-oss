package prompts

import (
	"strings"
	"testing"
)

func unwrap(prompt string) string {
	return strings.Join(strings.Fields(prompt), " ")
}

func TestTheAskGoesToThePhoneAsItStands(t *testing.T) {
	worker := unwrap(AgentSystem())
	if want := "`ask` stops you on the page you hold, and answers with what the " +
		"owner said. Ask once, in ordinary words, with everything you need in " +
		"the one question."; !strings.Contains(
		worker, want) {
		t.Errorf("the worker prompt does not say %q:\n%s", want, worker)
	}
}
