package runner

import (
	"testing"

	"errata-agent/internal/store"
)

func TestTheSitesTheWorkNamesAreTheSitesItIsGivenNotesFor(t *testing.T) {
	s := storeFor(t)
	for _, note := range []store.NoteInput{
		{Host: "hostelworld.com", TaskType: "search", Outcome: store.NoteWorked,
			Body: "Search and the date picker work; a delisted property redirects to " +
				"city search rather than answering 404."},
		{Host: "ticketmaster.com", TaskType: "search", Outcome: store.NoteWalled,
			Body: "Walled at search behind a bot check. The browser does not get past it."},
	} {
		if _, err := s.WriteNote(note); err != nil {
			t.Fatal(err)
		}
	}
	task, err := s.CreateTask("find three hostels in Kyoto on hostelworld.com",
		store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Price three",
		Brief: "read the published rates",
	})
	if err != nil {
		t.Fatal(err)
	}

	notes := NotesFor(s, task, step, nil)
	if len(notes) != 1 {
		t.Fatalf("notes = %+v, want the one site the ask names", notes)
	}
	if notes[0].Host != "hostelworld.com" {
		t.Errorf("the note handed over is about %s", notes[0].Host)
	}

	other, err := s.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Say it",
		Brief: "tell the owner what was found",
	})
	if err != nil {
		t.Fatal(err)
	}
	bare, err := s.CreateTask("tell me what you found", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if notes := NotesFor(s, bare, other, nil); len(notes) != 0 {
		t.Errorf("a step that names no site was handed %+v", notes)
	}
}

func TestOnlySomethingThatLooksLikeASiteIsLookedUp(t *testing.T) {
	for _, said := range []string{
		"the total was 4,200.50 and the tax 12.5",
		"see section 2.1.3 of the terms",
		"it costs $60. Book it.",
	} {
		if hosts := hostsNamed(said); len(hosts) != 0 {
			t.Errorf("%q read as the sites %v", said, hosts)
		}
	}
	for said, want := range map[string]string{
		"open https://www.hostelworld.com/hostels/asia": "hostelworld.com",
		"the ticketmaster.com page":                     "ticketmaster.com",
		"read www.notion.so/a-page and say":             "notion.so",
	} {
		hosts := hostsNamed(said)
		if len(hosts) != 1 || hosts[0] != want {
			t.Errorf("%q read as %v, want %q", said, hosts, want)
		}
	}
}

func TestTheRunnerWritesNoNotesOfItsOwn(t *testing.T) {
	s := storeFor(t)

	if _, err := s.WriteNote(store.NoteInput{
		Host: "hostelworld.com", TaskType: "search", Outcome: store.NoteWorked,
		Body: "a writer's own note", By: store.NoteByCode,
	}); err != nil {
		t.Fatalf("store.WriteNote is still the writers': %v", err)
	}
}

func storeFor(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
