package prompts

import (
	"errata-agent/internal/store"
	"strings"
	"testing"
)

func theTrip() store.StandingDocument {
	return store.StandingDocument{
		ID: "d1", Title: "New York, October",
		Brief:     "NYC, Oct 10–14, two of us, mid budget, no seafood",
		Notes:     "Dinner at Lucia is booked for the 11th (p3). Nothing else is booked.",
		Version:   2,
		UpdatedAt: "2026-09-03T12:00:00.000Z",
	}
}

func theSearch() store.StandingDocument {
	return store.StandingDocument{
		ID: "d2", Title: "Two-bed in Cambridge",
		Brief:     "Under £2,200, walkable to the station, from November.",
		Notes:     "Three viewings booked.",
		UpdatedAt: "2026-09-01T09:00:00.000Z",
	}
}

func TestTheStandingIndexIsALinePerDocument(t *testing.T) {
	var b strings.Builder
	b.WriteString("<standing>\n")
	for _, document := range []store.StandingDocument{theTrip(), theSearch()} {
		StandingEntry(&b, document)
	}
	b.WriteString("</standing>\n")
	prompt := b.String()
	for _, want := range []string{
		"<standing>",
		`<document id="d1" title="New York, October" updated="2026-09-03T12:00:00.000Z">`,
		"NYC, Oct 10–14, two of us, mid budget, no seafood",
		`<document id="d2" title="Two-bed in Cambridge"`,
		"</standing>",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the index does not carry %q:\n%s", want, prompt)
		}
	}

	if strings.Contains(prompt, "Dinner at Lucia is booked") {
		t.Errorf("the index carried a document's notes:\n%s", prompt)
	}
}

func TestStandingTextIsTheWholeDocument(t *testing.T) {
	text := StandingText(theTrip())
	for _, want := range []string{
		`<document id="d1" title="New York, October"`,
		"<brief>\nNYC, Oct 10–14",
		"<notes>\nDinner at Lucia is booked",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("standing_read does not answer with %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "<sources>") || strings.Contains(text, "<read>") {
		t.Errorf("standing_read carries a list beside the prose:\n%s", text)
	}
}
