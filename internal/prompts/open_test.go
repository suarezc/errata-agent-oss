package prompts

import (
	"strings"
	"testing"
)

func TestTheWorkerPromptSaysWhatOpenIs(t *testing.T) {
	prompt := AgentSystem()
	for _, want := range []string{
		"The browser is for doing things. `open` is for reading a page.",
		"Open it to read only when `open` on that host came back walled or as a " +
			"script-only shell.",
	} {
		if !strings.Contains(unwrap(prompt), want) {
			t.Errorf("the worker prompt no longer says %q", want)
		}
	}
}
