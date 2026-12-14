package readable

import (
	"strings"
	"testing"
)

const page = `# Hotel Vesta

- Rooms (https://example.com/rooms)
- Dining (https://example.com/dining)
- Offers (https://example.com/offers)
- Contact (https://example.com/contact)

## The two rooms

The double is a corner room on the fifth floor with a desk, a kettle and a view over 5th Street, and it sleeps two.

Doubles from $128 a night

The twin has the same desk and the same view, and it is the room the tech floor books when two of them are travelling together.

# More from us

- Careers (https://example.com/careers)
- Press (https://example.com/press)
- Privacy (https://example.com/privacy)

© 2026 Hotel Vesta`

func TestTheMainTextIsWhatThePageSays(t *testing.T) {
	main := Main(page)
	for _, want := range []string{
		"# Hotel Vesta", "## The two rooms",
		"corner room on the fifth floor", "Doubles from $128 a night",
		"the room the tech floor books",
	} {
		if !strings.Contains(main, want) {
			t.Errorf("the main text lost %q:\n%s", want, main)
		}
	}

	for _, gone := range []string{
		"Careers", "Press", "Privacy", "Offers", "Contact", "More from us", "© 2026",
	} {
		if strings.Contains(main, gone) {
			t.Errorf("the main text kept %q:\n%s", gone, main)
		}
	}
}

func TestAHeadingIsKeptWithWhatItIsOver(t *testing.T) {
	main := Main(page)
	if !strings.Contains(main, "# Hotel Vesta") {
		t.Errorf("the page's own name went: %s", main)
	}
	if strings.Contains(main, "# More from us") {
		t.Errorf("the heading of the footer stayed: %s", main)
	}
}

func TestARowOfATableIsKept(t *testing.T) {
	main := Main("# Rates\n\nDouble | $128 | sleeps 2\nTwin | $112 | sleeps 2")
	for _, want := range []string{"Double | $128", "Twin | $112"} {
		if !strings.Contains(main, want) {
			t.Errorf("the rates table lost %q:\n%s", want, main)
		}
	}
}

func TestAPageThatComesToNothingIsKeptWhole(t *testing.T) {
	nav := "- Home (https://example.com/)\n- About (https://example.com/about)"
	if main := Main(nav); main != nav {
		t.Errorf("main = %q, want the page as it stands", main)
	}
}

func TestTheHeadingIsThePagesOwnName(t *testing.T) {
	if got := Heading(page); got != "Hotel Vesta" {
		t.Errorf("heading = %q", got)
	}
	if got := Heading("No headings here, just a paragraph of words."); got != "" {
		t.Errorf("heading = %q, want none", got)
	}
}
