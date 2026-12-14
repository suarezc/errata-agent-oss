package prompts

import (
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/stress"
)

var noCutMarkers = []string{"…", "not shown", "truncated", "[clipped]"}

func assertNothingWasCut(t *testing.T, what, prompt string) {
	t.Helper()
	for _, marker := range noCutMarkers {
		if strings.Contains(prompt, marker) {
			t.Errorf("the %s prompt carries %q, so something was cut out of it", what, marker)
		}
	}
}

func TestUnderStressReadCarriesAHundredThousandCharacterDocumentWhole(t *testing.T) {
	fact := stress.Facts[1]
	notes, at := stress.Buried(202, 100_000, 60_000, fact.Text)
	document := store.StandingDocument{
		ID: "d1", Title: "The Larkspur library", Brief: "Everything about the reading room.",
		Notes: notes, Version: 9, UpdatedAt: "2026-09-08T12:00:00.000Z",
	}
	read := StandingText(document)
	t.Log(stress.Line("read", len(read), at))
	if !strings.Contains(read, fact.Text) ||
		!strings.Contains(read, stress.LastParagraph(notes)) {
		t.Error("read did not answer with the document whole")
	}
	assertNothingWasCut(t, "read", read)
}
