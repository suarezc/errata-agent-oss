package whatsapp

import "testing"

func TestOutboundMarkdownIsConvertedOrDropped(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"bold becomes WhatsApp's own":   {"the **Comedy Attic** is Friday", "the *Comedy Attic* is Friday"},
		"two of them in one line":       {"**a** and **b**", "*a* and *b*"},
		"a heading is its own words":    {"## What I found\nit is open", "What I found\nit is open"},
		"a bullet is a bullet":          {"- Lucia at 7:30\n- Mina at 8", "• Lucia at 7:30\n• Mina at 8"},
		"an asterisk bullet too":        {"* Lucia at 7:30", "• Lucia at 7:30"},
		"an indented bullet keeps it":   {"  - Mina at 8", "  • Mina at 8"},
		"a lone asterisk is somebody's": {"2 * 3 is 6", "2 * 3 is 6"},

		"a markdown link is the name and its address": {
			"it opens at 7 AM today. ([compositioncoffee.example](https://www.compositioncoffee.example/our-shop?utm_source=openai))",
			"it opens at 7 AM today. (compositioncoffee.example — https://www.compositioncoffee.example/our-shop)"},
		"a link with a bracketed name in prose": {
			"It was [Lumen Hotel San Francisco](https://www.lumenhotel.example/san-francisco/) in Mission Bay.",
			"It was Lumen Hotel San Francisco — https://www.lumenhotel.example/san-francisco/ in Mission Bay."},
		"tracking comes off a bare address too": {
			"https://pumphousecoffee.example/pages/cafe?utm_source=openai&utm_medium=x",
			"https://pumphousecoffee.example/pages/cafe"},
		"a question keeps its mark": {
			"Which one do you want? The first is at https://a.example/x?utm_source=openai — or the second?",
			"Which one do you want? The first is at https://a.example/x — or the second?"},
		"a real query survives": {
			"https://example.com/search?q=lucia&utm_source=openai",
			"https://example.com/search?q=lucia"},
		"plain sentences are untouched": {
			"I opened your trip, and the Attic is Friday 21 November at 9:30pm.",
			"I opened your trip, and the Attic is Friday 21 November at 9:30pm."},
	} {
		if got := plain(tc.in); got != tc.want {
			t.Errorf("%s: plain(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
}

func TestWhatGoesOutCarriesNoMarkdown(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	text(c, KindMessage, "t7", "## Found it\n\nThe **Comedy Attic** is Friday.")
	body := fake.messages()[0].Get("Body")
	if body != "Found it\n\nThe *Comedy Attic* is Friday." {
		t.Errorf("body = %q", body)
	}
}
