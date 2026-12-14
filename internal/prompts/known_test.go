package prompts

import (
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func aProfile() store.Owner {
	return store.Owner{
		Name: "Alex Rivera", Email: "alex@errata.example", Phone: "+1 561 555 0134",
		Address: "742 Evergreen Terrace\nApt 4", City: "East Peoria", Region: "IL",
		PostalCode: "61611", Country: "US", Timezone: "America/New_York",
		Notes: "I prefer Cinemark. No seafood. My partner is Dana.",
	}
}

func known(owner store.Owner, files []store.PreferenceFile) string {
	return head(Page{Owner: owner, Preferences: files})
}

func head(page Page) string {
	var b strings.Builder
	WriteHead(&b, page)
	return b.String()
}

func TestThePromptCarriesTheOwnersProfileWhole(t *testing.T) {
	prompt := known(aProfile(), []store.PreferenceFile{
		{ID: "movies", Aliases: []string{"cinema", "theaters"},
			Text: "The owner's usual theater is Cinemark East Peoria."},
		{ID: "people"},
	})
	for _, want := range []string{
		"name: Alex Rivera", "email: alex@errata.example",
		"phone: +1 561 555 0134", "city: East Peoria", "region: IL",
		"postal code: 61611", "country: US", "timezone: America/New_York",
		"<address>\n742 Evergreen Terrace\nApt 4\n</address>",

		"<notes>\nI prefer Cinemark. No seafood. My partner is Dana.\n</notes>",

		"## " + HeadOwner + "\n\n" + HeadPassage(HeadOwner),
		"## " + HeadSubjects, "- movies: cinema, theaters\n", "- people\n",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt does not carry %q:\n%s", want, prompt)
		}
	}

	if strings.Contains(prompt, "home ZIP") {
		t.Errorf("an unset field was written anyway:\n%s", prompt)
	}
}

func TestAnEmptyProfileWritesNothing(t *testing.T) {
	if prompt := known(store.Owner{}, nil); prompt != "" {
		t.Errorf("an empty profile wrote a block:\n%s", prompt)
	}
}

func TestTheHeadListsEachSubjectByItsIDAndAliasesAndNeverItsProse(t *testing.T) {
	page := head(Page{Preferences: []store.PreferenceFile{
		{ID: "errata-communication-style", Aliases: []string{"tone", "refusals"},
			Text: "**Say I don't know.** Inferred from how [[user]] answers: short volleys."},
		{ID: "food-and-drink"},
	}})
	for _, want := range []string{
		"<" + HeadBlock + ">\n## " + HeadSubjects + "\n\n" + HeadPassage(HeadSubjects) + "\n\n",
		"- errata-communication-style: tone, refusals\n",
		"- food-and-drink\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the head does not carry %q:\n%s", want, page)
		}
	}
	for _, gone := range []string{"Say I don't know.", "short volleys", "Inferred"} {
		if strings.Contains(page, gone) {
			t.Errorf("the head carries %q from inside a file:\n%s", gone, page)
		}
	}
}

func TestTheHeadIsOneDocumentInTheOrderOwnerSubjectsKnown(t *testing.T) {
	page := head(Page{Owner: store.Owner{Name: "Alex"},
		Preferences: []store.PreferenceFile{{ID: "food-and-drink", Aliases: []string{"food"}}},
		OnePager:    "## Access\n- the calendar is shared (t73)"})
	if strings.Count(page, "<"+HeadBlock+">") != 1 || strings.Count(page, "</"+HeadBlock+">") != 1 {
		t.Fatalf("the head is not one document:\n%s", page)
	}
	at := []int{}
	for _, part := range []string{"## " + HeadOwner, "## " + HeadSubjects, "## " + HeadKnown,
		"## Access"} {
		i := strings.Index(page, part)
		if i < 0 {
			t.Fatalf("the head does not carry %q:\n%s", part, page)
		}
		at = append(at, i)
	}
	for i := 1; i < len(at); i++ {
		if at[i] < at[i-1] {
			t.Errorf("the parts are out of order at %d:\n%s", i, page)
		}
	}
	for _, name := range []string{HeadOwner, HeadSubjects, HeadKnown} {
		if HeadPassage(name) == "" {
			t.Errorf("prompts/head.md has no passage under %q", name)
		}
	}
}

func TestAStoredPageOverTheCapIsServedWhole(t *testing.T) {
	files := []store.PreferenceFile{}
	for i := 0; i < 60; i++ {
		files = append(files, store.PreferenceFile{ID: fmt.Sprintf("subject-%d", i),
			Aliases: []string{"one word", "another word", "a third word"}})
	}
	lines := []string{}
	for i := 0; i < 400; i++ {
		lines = append(lines, fmt.Sprintf("- fact %d about the world (t%d)", i, i))
	}
	onePager := strings.Join(lines, "\n")
	if OnePagerWords(onePager) <= OnePagerCap {
		t.Fatalf("the page is %d words and the test needs one over %d",
			OnePagerWords(onePager), OnePagerCap)
	}
	var b strings.Builder
	measure := WriteHead(&b, Page{Owner: aProfile(), Preferences: files, OnePager: onePager})
	page := b.String()
	if !strings.Contains(page, "\n\n"+onePager+"\n</"+HeadBlock+">") {
		t.Errorf("the page was not served whole:\n%s", page[len(page)-400:])
	}
	if !strings.Contains(page, "- subject-59:") || strings.Contains(page, "not shown here") {
		t.Errorf("the head cut something:\n%s", page)
	}
	if !measure.Over || measure.Page != len([]rune(onePager)) {
		t.Errorf("the measure of an over-cap page = %+v", measure)
	}
}

func TestTheHeadMeasuresTheCardAndThePageApart(t *testing.T) {
	files := []store.PreferenceFile{{ID: "food-and-drink", Aliases: []string{"food"}}}
	var b strings.Builder
	measure := WriteHead(&b, Page{Owner: aProfile(), Preferences: files, OnePager: "- a fact"})
	card := len([]rune(strings.Join(cardParts(Page{Owner: aProfile(), Preferences: files}), "\n")))
	inner := strings.TrimSuffix(strings.TrimPrefix(b.String(), "\n<"+HeadBlock+">\n"),
		"</"+HeadBlock+">\n")
	if measure.Card != card || measure.Page != 8 || measure.Over ||
		measure.Chars != len([]rune(inner)) || measure.Card >= measure.Chars {
		t.Errorf("the measure = %+v, want card %d, page 8, chars %d", measure, card,
			len([]rune(inner)))
	}
	if last, composed := LastHead(); !composed || last != measure {
		t.Errorf("the last head = %+v, want %+v", last, measure)
	}
	fat := []store.PreferenceFile{}
	for i := 0; i < 400; i++ {
		fat = append(fat, store.PreferenceFile{ID: fmt.Sprintf("subject-%d", i),
			Aliases: []string{"one word", "another word", "a third word"}})
	}
	b.Reset()
	grown := WriteHead(&b, Page{Owner: aProfile(), Preferences: fat, OnePager: "- a fact"})
	if grown.Page != 8 || !strings.Contains(b.String(), "- subject-399:") ||
		!strings.HasSuffix(b.String(), "- a fact\n</"+HeadBlock+">\n") {
		t.Errorf("a card of 400 files cut the page or itself: %+v", grown)
	}
}
