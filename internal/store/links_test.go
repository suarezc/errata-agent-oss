package store

import (
	"errors"
	"testing"
)

func TestALinkResolvesByIdBySlugByAliasAndByTheOldForm(t *testing.T) {
	s := openTestStore(t)
	trip, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "Dec 3 to 17.",
		Aliases: []string{"Japan"}})
	if err != nil {
		t.Fatal(err)
	}
	if trip.Aliases[0] != "japan-trip" {
		t.Fatalf("aliases = %v, want the slug first", trip.Aliases)
	}
	links := s.Links()
	for _, link := range []string{trip.ID, "[[" + trip.ID + "]]", "japan-trip", "[[japan-trip]]",
		"JAPAN", "[[Japan-Trip]]"} {
		if got := links.Resolve(link); got != trip.ID {
			t.Errorf("Resolve(%q) = %q, want %s", link, got, trip.ID)
		}
	}
	for _, link := range []string{"user", "[[user]]"} {
		if got := links.Resolve(link); got != OwnerID {
			t.Errorf("Resolve(%q) = %q, want the owner", link, got)
		}
	}
	if got := links.Resolve("[[kyoto]]"); got != "" {
		t.Errorf("a link to nothing resolved to %q", got)
	}
}

func TestALinkToAFoldedPreferenceFileReadsTheFileItWentInto(t *testing.T) {
	s := openTestStore(t)
	if _, _, err := s.WritePreferenceFile(PreferenceFile{ID: "food-and-drink",
		Aliases: []string{"food-and-drink", "indian-food", "dining"}, Text: "Rules."}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStandingDocument(StandingInput{Title: "Dining club",
		Aliases: []string{"dining"}}); err != nil {
		t.Fatal(err)
	}
	links := s.Links()
	if got := links.Resolve("[[indian-food]]"); got != "food-and-drink" {
		t.Errorf("Resolve([[indian-food]]) = %q, want the file it went into", got)
	}
	if got := links.Resolve("dining"); got == "food-and-drink" || got == "" {
		t.Errorf("Resolve(dining) = %q, want the document that has the alias", got)
	}
}

func TestTwoDocumentsNeverAnswerToOneName(t *testing.T) {
	s := openTestStore(t)
	trip, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "Dec 3 to 17.",
		Aliases: []string{"japan"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStandingDocument(StandingInput{Title: "Japan rail pass", Notes: "Two weeks.",
		Aliases: []string{"Japan"}}); !errors.Is(err, ErrAliasTaken) {
		t.Errorf("a second document took the alias japan: %v", err)
	}
	pass, err := s.CreateStandingDocument(StandingInput{Title: "Japan rail pass", Notes: "Two weeks."})
	if err != nil {
		t.Fatal(err)
	}
	taken := []string{"japan-trip"}
	if _, _, err := s.UpdateStandingDocument(pass.ID, StandingUpdate{Aliases: &taken}); !errors.Is(err,
		ErrAliasTaken) {
		t.Errorf("an update took another document's slug: %v", err)
	}
	same, err := s.CreateStandingDocument(StandingInput{Title: "Japan trip", Notes: "A second one."})
	if err != nil {
		t.Fatal(err)
	}
	if same.Aliases[0] == "japan-trip" {
		t.Errorf("two documents answer to japan-trip")
	}
	if got := s.ResolveLink("japan-trip"); got != trip.ID {
		t.Errorf("japan-trip resolves to %q, want the first document %s", got, trip.ID)
	}
	if got := s.ResolveLink(same.Aliases[0]); got != same.ID {
		t.Errorf("%s resolves to %q, want %s", same.Aliases[0], got, same.ID)
	}
}
