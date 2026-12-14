package store

import (
	"strings"
	"testing"
)

func TestANoteIsIndexedWithTheHostAsItsTitle(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.WriteNote(NoteInput{
		Host:     "https://www.hostelworld.com/hostels/p/55501/sora-kyoto/",
		TaskType: "search", Outcome: NoteWorked,
		Body: "Search, the date picker and the property pages all work. " +
			"A delisted property does not 404: it redirects to city search.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteNote(NoteInput{
		Host: "ticketmaster.com", TaskType: "search", Outcome: NoteWalled,
		Body: "Walled at search behind PerimeterX. Do not grind.",
	}); err != nil {
		t.Fatal(err)
	}

	notes, err := s.NotesFor("hostelworld.com", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Host != "hostelworld.com" {
		t.Fatalf("notes = %+v", notes)
	}
	if notes[0].By != NoteByCode || notes[0].Seen != 1 {
		t.Errorf("the note = %+v", notes[0])
	}

	hits, err := s.SearchRecord([]string{"hostelworld", "perimeterx"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Errorf("a site note reached the record index: %+v", hits)
	}
}

func TestTheSameScarTwiceInADayIsTwoNotes(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 3; i++ {
		if _, err := s.WriteNote(NoteInput{
			Host: "hostelworld.com", TaskType: "read", Outcome: NoteShell,
			Body: "The property pages come back as a script shell with no prices.",
		}); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := s.NotesFor("hostelworld.com", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 {
		t.Fatalf("notes = %d, want the three that were written", len(notes))
	}
	seen := map[string]bool{}
	for _, note := range notes {
		if seen[note.ID] {
			t.Errorf("the same row twice: %s", note.ID)
		}
		seen[note.ID] = true
	}

	if _, err := s.WriteNote(NoteInput{
		Host: "hostelworld.com", TaskType: "read", Outcome: NoteWalled,
		Body: "The search page answered 403 to the reader.",
	}); err != nil {
		t.Fatal(err)
	}
	if notes, _ := s.NotesFor("hostelworld.com", 0); len(notes) != 4 {
		t.Errorf("notes = %d, want every one written", len(notes))
	}
}

func TestANoteIsStoredAsItWasWritten(t *testing.T) {
	s := openTestStore(t)
	name, email := "Alex Rivera", "alex@errata.example"
	phone, address := "+15615550123", "323 Rata Ave, Peoria"
	if _, _, err := s.UpdateOwner(OwnerUpdate{
		Name: &name, Email: &email, Phone: &phone, Address: &address,
	}); err != nil {
		t.Fatal(err)
	}
	for what, body := range map[string]string{
		"the name":    "Booked under Alex Rivera, which the form took.",
		"the email":   "The sign-in wants alex@errata.example and then a code.",
		"the phone":   "The form wants +15615550123 before it will show prices.",
		"the address": "Delivery to 323 Rata Ave, Peoria is offered at checkout.",
	} {
		written, err := s.WriteNote(NoteInput{
			Host: "hostelworld.com", TaskType: "booking", Outcome: NoteWorked, Body: body,
		})
		if err != nil {
			t.Errorf("a note carrying %s was refused: %v", what, err)
		} else if written.Body != body {
			t.Errorf("a note carrying %s was stored as %q", what, written.Body)
		}
	}
	long := strings.Repeat("the checkout holds the selection. ", 40)
	written, err := s.WriteNote(NoteInput{
		Host: "hostelworld.com", TaskType: "booking", Outcome: NoteExpired,
		Body: long,
	})
	if err != nil {
		t.Fatalf("a long note was refused: %v", err)
	}
	if written.Body != strings.TrimSpace(long) {
		t.Errorf("a %d-rune note was stored as %d runes",
			len([]rune(long)), len([]rune(written.Body)))
	}

	if _, err := s.WriteNote(NoteInput{
		Host: "hostelworld.com", TaskType: "booking", Outcome: NoteExpired,
		Body: "The checkout holds a selection for fifteen minutes and says so " +
			"with a countdown; the press has to happen inside it.",
	}); err != nil {
		t.Errorf("a note about the site was refused: %v", err)
	}
}

func TestTheHostIsTheSiteAndNotTheAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://www.hostelworld.com/hostels/p/55501/sora-kyoto/?checkin=2026-11-24": "hostelworld.com",
		"HOSTELWORLD.COM":                   "hostelworld.com",
		"http://127.0.0.1:3949/fixtures/x/": "127.0.0.1",
		"https://shop.example.co.uk/basket": "example.co.uk",
		"https://a.b.c.example.com/thing":   "example.com",
		"www.ticketmaster.com":              "ticketmaster.com",
		"":                                  "",
	} {
		if got := NoteHost(address); got != want {
			t.Errorf("NoteHost(%q) = %q, want %q", address, got, want)
		}
	}
}
