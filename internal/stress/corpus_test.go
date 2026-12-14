package stress

import (
	"strings"
	"testing"
)

func TestTheSameSeedIsTheSameText(t *testing.T) {
	first := Text(7, 50_000)
	second := Text(7, 50_000)
	if first != second {
		t.Fatal("the same seed gave two different corpora")
	}
	if other := Text(8, 50_000); other == first {
		t.Fatal("two seeds gave the same corpus")
	}
	if len(first) < 50_000 {
		t.Errorf("corpus = %d characters, want at least the 50,000 asked for", len(first))
	}
}

func TestTheCorpusIsParagraphsOfProse(t *testing.T) {
	body := Text(3, 20_000)
	paras := strings.Split(body, Separator)
	if len(paras) < 20 {
		t.Fatalf("paragraphs = %d, want prose rather than one block", len(paras))
	}
	longest, shortest := 0, len(body)
	for _, para := range paras {
		if strings.Contains(para, "\n") {
			t.Fatalf("a paragraph carries a newline of its own: %q", para)
		}
		if !strings.HasSuffix(para, ".") {
			t.Fatalf("a paragraph does not end in a sentence: %q", para)
		}
		if len(para) > longest {
			longest = len(para)
		}
		if len(para) < shortest {
			shortest = len(para)
		}
	}
	if longest == shortest {
		t.Error("every paragraph is the same length, which no document is")
	}
	if longest > 1_000 {
		t.Errorf("longest paragraph = %d characters, too coarse to bury a fact by offset", longest)
	}
}

func TestABuriedFactLandsWhereItWasAskedForAndOnlyThere(t *testing.T) {
	for _, size := range []struct {
		chars, at int
	}{
		{50_000, 25_000},
		{200_000, 120_000},
		{500_000, 300_000},
	} {
		fact := Facts[0]
		body, offset := Buried(11, size.chars, size.at, fact.Text)
		slack := size.at / 50
		if offset < size.at-slack || offset > size.at+slack {
			t.Errorf("a fact asked for at %d landed at %d, outside ±%d", size.at, offset, slack)
		}
		if !strings.HasPrefix(body[offset:], fact.Text) {
			t.Errorf("the fact is not at the offset the generator reported (%d)", offset)
		}
		if n := strings.Count(body, fact.Text); n != 1 {
			t.Errorf("the fact appears %d times, want once", n)
		}

		if !strings.Contains(body, Separator+fact.Text+Separator) {
			t.Error("the fact is not standing as a paragraph of its own")
		}
	}
}

func TestNoFactWordIsInTheVocabulary(t *testing.T) {
	body := strings.ToLower(Text(2, 200_000))
	for _, word := range FactWords {
		if strings.Contains(body, word) {
			t.Errorf("the corpus contains the fact word %q", word)
		}
	}
	for _, word := range strings.Fields(strings.ToLower(AbsentQuery)) {
		if strings.Contains(body, word) {
			t.Errorf("the corpus contains %q, which is meant to match nothing", word)
		}
	}
	for i := 1; i <= 40; i++ {
		fact := NumberedFact(i)
		for _, term := range strings.Fields(strings.ToLower(fact.Query)) {
			if strings.Contains(body, term) {
				t.Errorf("the corpus contains the query term %q of fact %d", term, i)
			}
		}
	}
}

func TestEveryNumberedFactIsItsOwn(t *testing.T) {
	seen := map[string]int{}
	for i := 1; i <= 40; i++ {
		fact := NumberedFact(i)
		seen[fact.Text]++
		seen[fact.Query]++
	}
	for text, n := range seen {
		if n != 1 {
			t.Errorf("%q appears %d times across the facts", text, n)
		}
	}
}

func TestLastParagraphIsTheTail(t *testing.T) {
	body := Text(5, 5_000)
	tail := LastParagraph(body)
	if !strings.HasSuffix(body, tail) || strings.Contains(tail, Separator) {
		t.Errorf("LastParagraph = %q", tail)
	}
}

func TestTheMeasurementLineSaysWhatTheTurnWasShown(t *testing.T) {
	if got := Line("close", 500_004, 300_000); got !=
		"turn=close chars=500004 est_tokens=125001 fact_at=300000" {
		t.Errorf("Line = %q", got)
	}
}
