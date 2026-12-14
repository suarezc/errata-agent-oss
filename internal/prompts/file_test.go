package prompts

import (
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
)

func TestThePromptSaysWhatWriteAndPrintDo(t *testing.T) {
	prompt := unwrap(AgentSystem())
	for _, want := range []string{
		"`write` puts a file on disk at the path you give. Its answer gives the file's artifact id.",
		"`print` makes a PDF of an html file you wrote. Its answer gives the PDF's artifact id.",
		"Your report carries the links its answer relies on.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt does not say %q", want)
		}
	}
	for _, gone := range []string{
		"An artifact is what you produced",
		"`evidence`",
		"`draft`",
		"`html`",
		"a draft or file as an artifact",
	} {
		if strings.Contains(prompt, gone) {
			t.Errorf("the prompt still says %q", gone)
		}
	}
}

func TestWriteTakesAPathAndContentAndNothingElse(t *testing.T) {
	params := string(schema.Write.ToolDef().Parameters)
	for _, want := range []string{`"path"`, `"content"`} {
		if !strings.Contains(params, want) {
			t.Errorf("the write schema has no %s: %s", want, params)
		}
	}
	for _, gone := range []string{`"summary"`, `"artifacts"`, `"kind"`, `"evidence"`,
		`"report"`, `"message"`} {
		if strings.Contains(params, gone) {
			t.Errorf("the write schema still has %s: %s", gone, params)
		}
	}
	if params := string(schema.Print.ToolDef().Parameters); !strings.Contains(params, `"path"`) {
		t.Errorf("the print schema has no path: %s", params)
	}
}
