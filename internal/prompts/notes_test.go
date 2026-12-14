package prompts

import (
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestTheNotesBlockIsOneLinePerScarAndIsCapped(t *testing.T) {
	var b strings.Builder
	WriteNotes(&b, []store.Note{
		{Host: "hostelworld.com", TaskType: "search", Outcome: store.NoteWorked,
			Body: "Search and the date picker work.", At: "2026-09-09T18:00:00Z"},
		{Host: "hostelworld.com", TaskType: "read", Outcome: store.NoteShell,
			Body: "The property pages\ncome back as a shell.", At: "2026-09-08T09:00:00Z"},
	})
	block := b.String()
	if !strings.HasPrefix(strings.TrimSpace(block), "<"+NotesBlock+">") ||
		!strings.HasSuffix(strings.TrimSpace(block), "</"+NotesBlock+">") {
		t.Fatalf("the block = %q", block)
	}
	for _, want := range []string{
		"- hostelworld.com · search · worked — Search and the date picker work. (2026-09-09)",
		"- hostelworld.com · read · shell — The property pages come back as a shell. (2026-09-08)",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("the block does not carry %q:\n%s", want, block)
		}
	}

	var empty strings.Builder
	WriteNotes(&empty, nil)
	if empty.String() != "" {
		t.Errorf("an empty block was written: %q", empty.String())
	}

	long := []store.Note{}
	for i := 0; i < 40; i++ {
		long = append(long, store.Note{
			Host: "hostelworld.com", TaskType: "search", Outcome: store.NoteWorked,
			Body: strings.Repeat("what this site does, at length. ", 4),
			At:   "2026-09-09T18:00:00Z",
		})
	}
	var capped strings.Builder
	shown := WriteNotes(&capped, long)
	if len([]rune(capped.String())) > NotesChars+300 {
		t.Errorf("the block ran to %d characters", len([]rune(capped.String())))
	}
	if !strings.Contains(capped.String(), "hostelworld.com") {
		t.Error("the capped block carries none of them")
	}

	if !strings.Contains(capped.String(), NotesMarker(len(long), len(shown))) {
		t.Errorf("the cut is silent:\n%s", capped.String())
	}
	if len(shown) == 0 || len(shown) >= len(long) {
		t.Errorf("shown = %d of %d", len(shown), len(long))
	}
}

func TestTheNotesBlockSaysWhenASiteHasMoreThanItShows(t *testing.T) {
	notes := []store.Note{}
	for i := 0; i < store.NotesPerHost+4; i++ {
		notes = append(notes, store.Note{
			Host: "hostelworld.com", TaskType: "search", Outcome: store.NoteWorked,
			Body: "one short thing this site does", At: "2026-09-09T18:00:00Z",
		})
	}
	var b strings.Builder
	shown := WriteNotes(&b, notes)
	if len(shown) != store.NotesPerHost {
		t.Errorf("shown = %d, want %d of the site's notes", len(shown), store.NotesPerHost)
	}
	if !strings.Contains(b.String(), NotesMarker(len(notes), store.NotesPerHost)) {
		t.Errorf("the block does not say the rest exist:\n%s", b.String())
	}

	if marker := NotesMarker(3, 3); marker != "" {
		t.Errorf("a block that left nothing out wrote %q", marker)
	}
}

func TestTheWorkerPromptSaysWhatTheNotesBlockIs(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{
		"`<notes>`: this agent's scars on the sites this work touches.",
		"A note is about a site, never about the owner.",

		"`<hints>` on a page is what earlier work learned there. Read it first.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}

	if strings.Contains(worker, "search_record for notes") {
		t.Error("the worker is told to search for its own notes")
	}
}

func TestTheDeliverableCarriesItsLinksAndIsWhatGoesOut(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{

		"Every place, product, page or person you name carries its link, wherever " +
			"the link came from.",

		"Use `tell` to send a message to the owner. It is the only way they " +
			"hear from you.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}
