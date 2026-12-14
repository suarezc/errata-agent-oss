package prompts

import (
	"strings"
	"testing"
)

func TestAWorkerIsToldAFailureNamesWhatStoppedIt(t *testing.T) {
	system := AgentSystem()
	const want = "Where something stopped you, say what stopped you: the page that " +
		"refused, the control that won't act, the fact only the owner has. " +
		"Don't list what is left to do."
	if !strings.Contains(unwrap(system), want) {
		t.Errorf("the prompt does not say what a failure is:\n%s", system)
	}
}
