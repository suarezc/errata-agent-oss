package tools

import "testing"

func TestASearchResultCarriesNoTracking(t *testing.T) {
	in := "https://www.compositioncoffee.example/our-shop?utm_source=openai — Composition Coffee — Specialty.\n" +
		"https://example.com/search?q=lucia&utm_source=openai&utm_medium=x — Lucia — A table.\n" +
		"https://pumphousecoffee.example/pages/cafe — Pumphouse — Plain."
	want := "https://www.compositioncoffee.example/our-shop — Composition Coffee — Specialty.\n" +
		"https://example.com/search?q=lucia — Lucia — A table.\n" +
		"https://pumphousecoffee.example/pages/cafe — Pumphouse — Plain."
	if got := Untracked(in); got != want {
		t.Errorf("Untracked =\n%s\nwant\n%s", got, want)
	}
}
