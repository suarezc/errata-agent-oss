package store

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/embed"
)

var lumaLike = []Reference{
	{URL: "https://hotel.example/stay/", Title: "Stay",
		Body: "# Stay\n\n## Parking\n\nValet parking is $90 a night.\n\nCharging an electric vehicle costs $40 a night.\n\n" +
			"## Pets\n\nPets are not accepted. Service animals are welcome."},
	{URL: "https://hotel.example/dine/", Title: "Dine",
		Body: "# Dine & Drink\n\n## Hours\n\n### Cavana\n\nSunday - Thursday, 4:00 pm - 10:00 pm\n\n" +
			"### Twyne Coffee Bar\n\nMonday - Friday, 6:00 am - 3:00 pm"},
}

func referenceSearch(t *testing.T, s *Store, query string) []RecordHit {
	t.Helper()
	found, err := s.Search(context.Background(), SearchQuery{Text: query, Words: Terms(query),
		Scope: ScopeReference})
	if err != nil {
		t.Fatal(err)
	}
	return found.Hits
}

func TestASectionKeepsTheHeadingsItSitsUnder(t *testing.T) {
	sections := SectionsOf(lumaLike[1].Body)
	if len(sections) != 1 {
		t.Fatalf("a short page split into %d sections: %q", len(sections), sections)
	}
	if !strings.HasPrefix(sections[0], "Dine & Drink › Hours\n") ||
		!strings.Contains(sections[0], "### Cavana\n\nSunday - Thursday, 4:00 pm - 10:00 pm") {
		t.Fatalf("the section lost its headings:\n%s", sections[0])
	}
	long := "# Rooms\n\n" + strings.Repeat("A quiet room with a view of the bay. ", 80)
	for _, section := range SectionsOf(long) {
		if len(section) > referenceSectionChars+len("Rooms\n\n") {
			t.Fatalf("a section ran to %d characters", len(section))
		}
		if !strings.HasPrefix(section, "Rooms\n") {
			t.Fatalf("a cut section lost its heading: %q", section[:40])
		}
	}
	sections = SectionsOf(lumaLike[0].Body)
	if len(sections) != 2 || !strings.HasPrefix(sections[1], "Stay › Pets") {
		t.Fatalf("each second-level heading opens a section: %q", sections)
	}
}

func TestAPageIsFoundBySectionAndALaterLoadRetiresIt(t *testing.T) {
	s := openTestStore(t)
	if err := s.LoadReferences(lumaLike); err != nil {
		t.Fatal(err)
	}
	hits := referenceSearch(t, s, "how much is valet parking")
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "$90") || hits[0].Title != "Stay" {
		t.Fatalf("parking found %+v", hits)
	}
	hits = referenceSearch(t, s, "are pets allowed")
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "not accepted") || strings.Contains(hits[0].Body, "$90") {
		t.Fatalf("pets found %+v; each section is its own hit", hits)
	}
	if found, _ := s.Search(context.Background(), SearchQuery{Words: Terms("valet parking")}); len(found.Hits) != 0 {
		t.Fatalf("a search with no scope found the business's pages: %+v", found.Hits)
	}
	first, _ := s.References()

	again := []Reference{{URL: "https://hotel.example/stay", Title: "Stay",
		Body: "# Stay\n\n## Parking\n\nValet parking is $95 a night."}}
	if err := s.LoadReferences(again); err != nil {
		t.Fatal(err)
	}
	hits = referenceSearch(t, s, "valet parking")
	if len(hits) != 1 || !strings.Contains(hits[0].Body, "$95") {
		t.Fatalf("after the second load parking found %+v", hits)
	}
	if hits := referenceSearch(t, s, "cavana"); len(hits) != 0 {
		t.Fatalf("a page the second load left out is still found: %+v", hits)
	}
	old, err := s.GetArtifact(first[0].ID)
	if err != nil || old.Meta[referenceRetired] == nil {
		t.Fatalf("the first load's page is %+v, %v; it stays in the record, retired", old.Meta, err)
	}
	page, ok, err := s.ReferenceAt("https://hotel.example/stay/")
	if err != nil || !ok || !strings.Contains(page.Body, "$95") {
		t.Fatalf("the current stay page read as %q, %v, %v", page.Body, ok, err)
	}
	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	if hits := referenceSearch(t, s, "cavana"); len(hits) != 0 {
		t.Fatalf("a rebuilt index found a retired page: %+v", hits)
	}
}

func TestAPageIsFoundByMeaningWhenNoWordMatches(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a", Same: map[string]string{
		"dog": "pets", "dogs": "pets", "bring": "accepted",
	}})
	if err := s.LoadReferences(lumaLike); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	hits := referenceSearch(t, s, "can I bring my dog")
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "Pets are not accepted") {
		t.Fatalf("a question with no word of the page found %+v", hits)
	}
}
