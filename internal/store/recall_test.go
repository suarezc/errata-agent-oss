package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const recallTop = 10

const guidePassages = 300

type recallFixture struct {
	s     *Store
	where map[string]string
}

func recallRecord(t *testing.T) recallFixture {
	t.Helper()
	s := openTestStore(t)
	where := map[string]string{}
	for _, file := range []PreferenceFile{
		{
			ID: "food-and-drink",
			Aliases: []string{"food", "breakfast", "bagels", "coffee", "restaurants", "groceries",
				"lunch", "dinner", "snacks", "diet", "allergies", "takeout"},
			Text: "What the owner eats and drinks, as [[user]] has said it across several " +
				"tasks and corrected it when this agent got it wrong.\n\nThe paragraphs below are " +
				"the ones that held after a correction or were said more than once." +
				"\n\nAn everything bagel with scallion cream cheese, toasted.\n\nAn oat milk cortado with no sugar.",
		},
		{
			ID:      "housing",
			Aliases: []string{"housing", "apartment", "landlord", "lease", "rent"},
			Text: "Where the owner lives and who runs the building." +
				"\n\nThe deposit is two months, held by the managing agent.\n\nThe doorman takes packages until ten at night.",
		},
		{
			ID:      "screenshots",
			Aliases: []string{"screenshots", "screen captures", "images"},
			Text: "How the owner wants a picture of a screen handled." +
				"\n\nCrop to the part that matters before it is sent.",
		},
		{
			ID:      "errata-reminders",
			Aliases: []string{"reminders", "alarms", "calendar"},
			Text: "How this agent sets a reminder for the owner." +
				"\n\nUse the personal calendar, never the work one.",
		},
		{
			ID:      "fitness",
			Aliases: []string{"gym", "fitness", "exercise"},
			Text: "How the owner keeps fit." +
				"\n\nThe membership renews every March at the front desk.",
		},
		{
			ID:      "travel",
			Aliases: []string{"travel", "flights", "trains", "hotels"},
			Text: "How the owner likes to get somewhere." +
				"\n\nAn aisle seat on anything over two hours.",
		},
	} {
		written, _, err := s.WritePreferenceFile(file)
		if err != nil {
			t.Fatal(err)
		}
		where[file.ID] = written.ID
	}

	var guide strings.Builder
	for i := 1; i <= guidePassages; i++ {
		if i == 150 {
			guide.WriteString("Koval's on Grand Street bakes bialys, which are not the same thing at all.\n\n")
			continue
		}
		fmt.Fprintf(&guide, "Stop %d: plain bagels, sesame bagels, coffee.\n\n", i)
	}
	long, err := s.AddArtifact(ArtifactInput{
		Kind:  KindSource,
		Title: "The New York breakfast field guide: bagels, coffee and food on the go",
		Body:  guide.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	where["guide"] = long.ID

	search, err := s.CreateStandingDocument(StandingInput{
		Title: "Apartment search, spring 2026",
		Brief: "Two bedrooms near a subway line.",
		Notes: "Three viewings so far. The one on Carroll Street had the best light.",
	})
	if err != nil {
		t.Fatal(err)
	}
	where["apartment-search"] = search.ID

	gym, err := s.CreateStandingDocument(StandingInput{
		Title: "Gym", Brief: "Somewhere within a walk of the new flat.",
	})
	if err != nil {
		t.Fatal(err)
	}
	where["gym"] = gym.ID

	for i, body := range []string{
		"The dentist moved the cleaning to Thursday. Three reminders are set for it.",
		"The gym closes at ten on weekdays and eight on Sundays.",
		"The printer on the fourth floor jams on heavy paper.",
		"Alarms at six, alarms at half past six, alarms at seven.",
		"The rental car deposit comes back in five days.",
	} {
		a, err := s.AddArtifact(ArtifactInput{
			Kind: KindSource, Title: fmt.Sprintf("Notes %d", i+1), Body: body,
		})
		if err != nil {
			t.Fatal(err)
		}
		where[fmt.Sprintf("notes-%d", i+1)] = a.ID
	}
	if err := s.Append(MessageEvents.Inbound, EventIDs{},
		map[string]any{"text": "Remind me when the lease renewal letter comes."}); err != nil {
		t.Fatal(err)
	}
	return recallFixture{s: s, where: where}
}

type recallCase struct {
	family string
	query  string
	want   string
	within int
}

var recallCases = []recallCase{
	{"alias", "breakfast", "food-and-drink", 2},
	{"alias", "landlord", "housing", 1},
	{"alias", "lease", "housing", 1},
	{"alias", "screenshots", "screenshots", 1},
	{"alias", "reminders", "errata-reminders", 1},
	{"alias", "flights", "travel", 1},
	{"flood", "bagels", "food-and-drink", recallTop},
	{"flood", "coffee", "food-and-drink", recallTop},
	{"flood", "food", "food-and-drink", recallTop},
	{"flood", "bagels breakfast", "food-and-drink", recallTop},
	{"alias-over-body", "alarms", "errata-reminders", 1},
	{"alias-over-body", "gym", "fitness", 2},
	{"conjunction", "housing deposit", "housing", 1},
	{"conjunction", "gym membership", "fitness", 1},
	{"multi-word", "reminders calendar", "errata-reminders", 1},
	{"multi-word", "screen captures", "screenshots", 1},
	{"title", "field guide", "guide", 1},
	{"title", "apartment search", "apartment-search", 1},
	{"body", "doorman", "housing", 1},
	{"body", "scallion", "food-and-drink", 1},
	// The guide and the notes are raw pages: koval and printer are said
	// only in their bodies, which a raw page does not carry into the word
	// index.
	{"body-of-a-page", "koval", "", 0},
	{"body-of-a-page", "printer", "", 0},
	{"nothing", "trombone reykjavik", "", 0},
}

func TestTheRecordRecallsWhatItHolds(t *testing.T) {
	r := recallRecord(t)
	held, aliases, aliasHeld := 0, 0, 0
	for _, c := range recallCases {
		hits, err := r.s.SearchRecord(strings.Fields(c.query))
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, hit := range hits {
			if seen[hit.hit] {
				t.Errorf("%q: %s holds more than one slot", c.query, hit.hit)
			}
			seen[hit.hit] = true
		}
		rank := 0
		for i, hit := range hits {
			if c.want != "" && hit.ID == r.where[c.want] {
				rank = i + 1
				break
			}
		}
		ok := false
		switch {
		case c.want == "":
			ok = len(hits) == 0
		default:
			ok = rank > 0 && rank <= c.within
		}
		if c.family == "alias" || c.family == "flood" || c.family == "alias-over-body" {
			aliases++
			if ok {
				aliasHeld++
			}
		}
		if ok {
			held++
		}
		shown := "—"
		if rank > 0 {
			shown = fmt.Sprintf("%d", rank)
		}
		t.Logf("%-10s %-22q want %-18s within %-2d rank %-3s of %d documents",
			c.family, c.query, c.want, c.within, shown, len(hits))
		if !ok {
			if c.want == "" {
				t.Errorf("%q: want nothing, got %d hits", c.query, len(hits))
			} else {
				t.Errorf("%q: want %s within the top %d, it is at rank %s of %d",
					c.query, c.want, c.within, shown, len(hits))
			}
		}
	}
	t.Logf("recall: %d/%d cases hold; alias hit rate %d/%d", held, len(recallCases),
		aliasHeld, aliases)
}

func TestOneDocumentHoldsOneSlot(t *testing.T) {
	r := recallRecord(t)
	hits, err := r.s.SearchRecord([]string{"bagels"})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, hit := range hits {
		ids[hit.ID] = true
	}
	if len(ids) != len(hits) {
		t.Errorf("%d hits name %d documents", len(hits), len(ids))
	}
	for _, want := range []string{"guide", "food-and-drink"} {
		if !ids[r.where[want]] {
			t.Errorf("%q did not return %s: %d hits", "bagels", want, len(hits))
		}
	}
}

func TestAHitCarriesItsTitleAndAPassage(t *testing.T) {
	r := recallRecord(t)
	for _, c := range []struct{ query, want, title, body string }{
		{"doorman", "housing", "housing", "doorman"},
		{"landlord", "housing", "housing", "Where the owner lives"},
	} {
		hits, err := r.s.SearchRecord([]string{c.query})
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) == 0 || hits[0].ID != r.where[c.want] {
			t.Fatalf("%q: hits = %+v", c.query, hits)
		}
		if !strings.HasPrefix(hits[0].Title, c.title) || !strings.Contains(hits[0].Body, c.body) {
			t.Errorf("%q: title %q, body %q", c.query, hits[0].Title, hits[0].Body)
		}
	}
}

// TestARawPageHitCarriesNoBodyPassage covers the guide, a raw page found by
// its title: its body is a copy of what the page said when it was read, not
// word-indexed, so the hit has no passage to show.
func TestARawPageHitCarriesNoBodyPassage(t *testing.T) {
	r := recallRecord(t)
	hits, err := r.s.SearchRecord([]string{"field", "guide"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].ID != r.where["guide"] {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Body != "" {
		t.Errorf("the guide answered a body passage: %q", hits[0].Body)
	}
}

func TestTitleAndHeadingAreIndexedOncePerDocument(t *testing.T) {
	r := recallRecord(t)
	var heads, passages int
	if err := r.s.q.QueryRow(
		`SELECT count(CASE WHEN body = '' THEN 1 END), count(CASE WHEN body <> '' THEN 1 END)
		 FROM record_pieces WHERE hit = ?`, r.where["guide"]).Scan(&heads, &passages); err != nil {
		t.Fatal(err)
	}
	// The guide is a raw page: only its head row is indexed, with no
	// passages, since a saved page's body is not word-indexed.
	if heads != 1 || passages != 0 {
		t.Errorf("the guide is %d head rows and %d passages, want 1 and 0 for a raw page",
			heads, passages)
	}

	var headsPref, passagesPref, stamped int
	if err := r.s.q.QueryRow(
		`SELECT count(CASE WHEN body = '' THEN 1 END), count(CASE WHEN body <> '' THEN 1 END),
		        count(CASE WHEN body <> '' AND (title <> '' OR heading <> '') THEN 1 END)
		 FROM record_pieces WHERE hit = ?`,
		r.where["food-and-drink"]).Scan(&headsPref, &passagesPref, &stamped); err != nil {
		t.Fatal(err)
	}
	if headsPref != 1 || passagesPref != 4 || stamped != 0 {
		t.Errorf("food-and-drink is %d head rows and %d passages, %d of them stamped with the title",
			headsPref, passagesPref, stamped)
	}
}

// TestASourceFoundByItsTitleAnswersWithNoLead covers a raw page found by a
// word only its title carries: the body it said is not word-indexed, so the
// hit has no passage to show, and a page that said the word only in its body
// (Rail passes) is out of reach of the query altogether.
func TestASourceFoundByItsTitleAnswersWithNoLead(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("two nights in Kyoto", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []ArtifactInput{
		{Title: "Kyoto station hotels", Body: "Three hotels within a walk.\n\n" +
			"The Granvia is inside the building.\n\nThe Keihan is across the road."},
		{Title: "Rail passes", Body: "It costs 50,000 yen for seven days.\n\n" +
			"The pass covers the line from Tokyo to Kyoto and the airport train."},
	} {
		source.TaskID, source.Kind = task.ID, KindSource
		if _, err := s.AddArtifact(source); err != nil {
			t.Fatal(err)
		}
	}
	other, err := s.CreateTask("a week in Osaka", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(ArtifactInput{TaskID: other.ID, Kind: KindSource,
		Title: "Kyoto day trips", Body: "Nara and Kyoto are an hour away."}); err != nil {
		t.Fatal(err)
	}
	found, err := s.Search(context.Background(),
		SearchQuery{Text: "kyoto", Words: []string{"kyoto"}, Task: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Hits) != 1 || found.Hits[0].Title != "Kyoto station hotels" ||
		found.Hits[0].Body != "" {
		t.Errorf("hits = %+v", found.Hits)
	}
}
