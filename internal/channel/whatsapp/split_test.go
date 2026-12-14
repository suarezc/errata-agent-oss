package whatsapp

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func check(t *testing.T, given string, max int, parts []string) {
	t.Helper()
	for index, part := range parts {
		if len(part) > max {
			t.Errorf("part %d is %d bytes, over the %d cap: %q", index+1, len(part), max, part)
		}
		if part != strings.TrimSpace(part) {
			t.Errorf("part %d starts or ends in whitespace: %q", index+1, part)
		}
		if !utf8.ValidString(part) {
			t.Errorf("part %d was cut inside a rune: %q", index+1, part)
		}
		if part == "" {
			t.Errorf("part %d is empty", index+1)
		}
	}
	if got, want := squeeze(strings.Join(parts, "")), squeeze(given); got != want {
		t.Errorf("the parts are not the message:\n got %q\nwant %q", got, want)
	}
}

func squeeze(text string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\t' {
			return -1
		}
		return r
	}, text)
}

func TestAMessageIsDividedAtTheCoarsestSeamThatFits(t *testing.T) {
	for _, c := range []struct {
		name  string
		given string
		max   int
		want  []string
	}{{
		name:  "under the cap it is one message, exactly as it was written",
		given: "Two seats at 7:30.\n\n  Lucia · Thu Sep 3",
		max:   MaxBody,
		want:  []string{"Two seats at 7:30.\n\n  Lucia · Thu Sep 3"},
	}, {
		name:  "two paragraphs over the cap break at the blank line",
		given: "The first thing worth saying.\n\nThe second thing worth saying.",
		max:   40,
		want:  []string{"The first thing worth saying.", "The second thing worth saying."},
	}, {
		name: "a paragraph too long for a part breaks at its line breaks",
		given: "Lucia at 7:30 on Thursday\nMisi at 8:00 on Thursday\n" +
			"Rosalia's at 8:15 on Friday",
		max: 60,
		want: []string{
			"Lucia at 7:30 on Thursday\nMisi at 8:00 on Thursday",
			"Rosalia's at 8:15 on Friday",
		},
	}, {
		name:  "a line too long for a part breaks at the last space before the cap",
		given: "one two three four five six seven eight nine ten",
		max:   20,
		want:  []string{"one two three four", "five six seven eight", "nine ten"},
	}, {
		name:  "a run with no space in it is cut at the cap, and nowhere else",
		given: "look: aaaaaaaaaaaaaaaaaaaaaaaaaaaa done",
		max:   12,
		want:  []string{"look:", "aaaaaaaaaaaa", "aaaaaaaaaaaa", "aaaa done"},
	}, {

		name:  "a link at the foot travels with the paragraph it is in",
		given: "It opens at 10am on Sunday.\n\nAnd it closes at 4pm.\n\nhttps://a.example/x",
		max:   45,
		want: []string{
			"It opens at 10am on Sunday.",
			"And it closes at 4pm.\n\nhttps://a.example/x",
		},
	}, {
		name: "two links on two lines pack like any two lines",
		given: "It opens at 10am on Sunday.\n\nAnd it closes at 4pm.\n\n" +
			"https://a.example/x\nhttps://b.example/y",
		max: 55,
		want: []string{
			"It opens at 10am on Sunday.\n\nAnd it closes at 4pm.",
			"https://a.example/x\nhttps://b.example/y",
		},
	}, {
		name: "a heading over its links is one paragraph and stays one",
		given: "It opens at 10am on Sunday.\n\nAnd it closes at 4pm.\n\nSources:\n" +
			"https://a.example/x\nhttps://b.example/y",
		max: 64,
		want: []string{
			"It opens at 10am on Sunday.\n\nAnd it closes at 4pm.",
			"Sources:\nhttps://a.example/x\nhttps://b.example/y",
		},
	}, {
		name:  "a message that is nothing but links is still divided in order",
		given: "https://a.example/xxxxxxxxx\nhttps://b.example/yyyyyyyyy",
		max:   30,
		want:  []string{"https://a.example/xxxxxxxxx", "https://b.example/yyyyyyyyy"},
	}, {
		name:  "nothing to say is nothing sent",
		given: "   \n  ",
		max:   MaxBody,
		want:  nil,
	}} {
		t.Run(c.name, func(t *testing.T) {
			got := Parts(c.given, c.max)
			if len(got) != len(c.want) {
				t.Fatalf("parts = %d, want %d: %q", len(got), len(c.want), got)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("part %d = %q\n          want %q", i+1, got[i], c.want[i])
				}
			}
			check(t, c.given, c.max, got)
		})
	}
}

func TestMultiByteTextIsNeverCutInsideARune(t *testing.T) {
	for _, given := range []string{
		strings.Repeat("é", 2000),
		strings.Repeat("— ¥1,200 — 🛏 a room in Nakano with a window\n", 90),
		strings.Repeat("東京都中野区のワンルーム、家賃は¥120,000です。", 200),
		strings.Repeat("🛏🛏🛏", 900),
	} {
		parts := Parts(given, MaxBody)
		if len(parts) < 2 {
			t.Fatalf("%d bytes went out in %d parts", len(given), len(parts))
		}
		check(t, given, MaxBody, parts)
	}
}

func TestTheAnswerThatWasCutOffGoesOutWhole(t *testing.T) {
	body := t82Answer()
	if chars := len([]rune(body)); chars < 1650 || chars > 1750 {
		t.Fatalf("the reconstructed answer is %d characters, not t82's shape", chars)
	}
	parts := Parts(body, MaxBody)
	if len(parts) != 2 {
		t.Fatalf("parts = %d: %q", len(parts), parts)
	}

	check(t, body, MaxBody, parts)

	if !strings.Contains(parts[0], "move-in dates and room preparation differ") {
		t.Errorf("the caveat is not whole in the first part: %q", parts[0])
	}

	joined := strings.Join(parts, "\n")
	for _, link := range []string{
		"https://listings.example/amsterdam/zuidas-studio-1450",
		"https://listings.example/amsterdam/de-pijp-one-bed-1675",
		"https://listings.example/amsterdam/oud-west-studio-1395",
	} {
		if !strings.Contains(joined, link) {
			t.Errorf("%s never went", link)
		}
	}
}

func t82Answer() string {
	return `1. Zuidas studio, EUR 1,450/month - 42 m2 - available Oct 1 - deposit EUR 2,900
   Furnished, 12-month contract, eight minutes from the station on foot.
2. De Pijp one-bed, EUR 1,675/month - 51 m2 - available Sep 15 - deposit EUR 3,350
   Unfurnished, energy label C, and no agency fee on this listing.
3. Oud-West studio, EUR 1,395/month - 38 m2 - available Nov 1 - deposit EUR 1,395
   Furnished, six-month break clause, bike storage in the building.
4. Amstelveen two-bed, EUR 1,720/month - 68 m2 - available Oct 15 - deposit EUR 3,440
   Unfurnished, parking included, 22 minutes to the office by tram.
5. Jordaan studio, EUR 1,590/month - 35 m2 - available Sep 20 - deposit EUR 3,180
   Furnished, top floor, but no lift, and the cheapest of the central ones.
6. Noord one-bed, EUR 1,310/month - 55 m2 - available Dec 1 - deposit EUR 2,620
   Furnished, new build, and the ferry to Centraal runs all night for free.

Bottom line: 3 is the cheapest way into the centre and 6 is the cheapest of the six outright, but 6 does not start until December, which is two months after the date you gave me.

Next: tell me which two you want to see and I will write to both agents this afternoon asking for viewing slots before the weekend.

Worth knowing: the deposits are not comparable across the six, because move-in dates and room preparation differ, and two of the landlords count the first month as part of it.

What I did not do: nobody has been contacted, no viewing has been booked, and nothing has been paid or promised on your behalf.

https://listings.example/amsterdam/zuidas-studio-1450
https://listings.example/amsterdam/de-pijp-one-bed-1675
https://listings.example/amsterdam/oud-west-studio-1395`
}
