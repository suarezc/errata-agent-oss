package stress

import (
	"fmt"
	"strings"
)

type prng struct{ state uint64 }

func (p *prng) next() uint64 {
	p.state += 0x9E3779B97F4A7C15
	z := p.state
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

func (p *prng) intn(n int) int { return int(p.next() % uint64(n)) }

var vocabulary = []string{
	"about", "after", "again", "against", "almost", "already", "although",
	"always", "among", "another", "answer", "anything", "around", "arrived",
	"because", "become", "been", "before", "began", "behind", "being",
	"believe", "beside", "better", "between", "beyond", "both", "brought",
	"business", "called", "cannot", "carried", "certain", "change", "children",
	"clear", "close", "company", "consider", "country", "course", "decided",
	"different", "difficult", "during", "early", "either", "enough", "even",
	"every", "example", "expected", "family", "father", "field", "final",
	"first", "follow", "found", "friend", "further", "general", "given",
	"going", "great", "group", "hand", "happened", "having", "head", "heard",
	"held", "high", "himself", "history", "hold", "hope", "house", "however",
	"human", "idea", "important", "increase", "indeed", "instead", "interest",
	"issue", "itself", "keep", "kind", "knew", "known", "large", "last",
	"later", "least", "leave", "less", "letter", "level", "life", "light",
	"likely", "line", "little", "local", "long", "look", "made", "make",
	"many", "matter", "mean", "meeting", "member", "might", "mind", "moment",
	"money", "month", "morning", "most", "mother", "move", "much", "must",
	"name", "national", "near", "need", "never", "next", "night", "note",
	"nothing", "number", "often", "once", "only", "open", "order", "other",
	"over", "part", "particular", "party", "people", "perhaps", "period",
	"person", "place", "plan", "point", "policy", "political", "position",
	"possible", "power", "present", "president", "press", "price", "probably",
	"problem", "process", "provide", "public", "question", "quite", "rate",
	"rather", "real", "really", "reason", "recent", "record", "remember",
	"report", "require", "rest", "result", "return", "right", "same", "school",
	"second", "seem", "seen", "sense", "service", "several", "shall", "short",
	"should", "side", "significant", "similar", "simple", "since", "single",
	"small", "social", "some", "sometimes", "soon", "sort", "sound", "special",
	"stage", "stand", "start", "state", "still", "story", "street", "strong",
	"student", "study", "subject", "such", "sure", "system", "table", "take",
	"team", "tell", "term", "than", "that", "their", "them", "then", "there",
	"these", "they", "thing", "think", "third", "those", "though", "thought",
	"three", "through", "time", "today", "together", "took", "toward", "town",
	"turn", "under", "understand", "until", "upon", "used", "usually", "value",
	"various", "very", "view", "voice", "wait", "walk", "want", "water", "week",
	"well", "were", "what", "when", "where", "whether", "which", "while",
	"white", "whole", "will", "with", "within", "without", "word", "work",
	"world", "would", "write", "year", "young",
}

func (p *prng) sentence() string {
	n := 6 + p.intn(15)
	words := make([]string, 0, n)
	for i := 0; i < n; i++ {
		word := vocabulary[p.intn(len(vocabulary))]
		if i == 0 {
			word = strings.ToUpper(word[:1]) + word[1:]
		}
		words = append(words, word)
	}

	if n > 10 {
		at := 3 + p.intn(n-6)
		words[at] += ","
	}
	return strings.Join(words, " ") + "."
}

func (p *prng) paragraph() string {
	n := 2 + p.intn(5)
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, p.sentence())
	}
	return strings.Join(out, " ")
}

const Separator = "\n\n"

func paragraphs(seed int64, chars int) []string {
	p := &prng{state: uint64(seed)}
	out := []string{}
	total := 0
	for total < chars {
		para := p.paragraph()
		out = append(out, para)
		total += len(para) + len(Separator)
	}
	return out
}

func Text(seed int64, chars int) string {
	return strings.Join(paragraphs(seed, chars), Separator)
}

func Buried(seed int64, chars, at int, fact string) (string, int) {
	paras := paragraphs(seed, chars)

	best, offset, run := 0, 0, 0
	for i := 0; i <= len(paras); i++ {
		if i == 0 || abs(run-at) < abs(offset-at) {
			best, offset = i, run
		}
		if i < len(paras) {
			run += len(paras[i]) + len(Separator)
		}
	}
	with := make([]string, 0, len(paras)+1)
	with = append(with, paras[:best]...)
	with = append(with, fact)
	with = append(with, paras[best:]...)
	return strings.Join(with, Separator), offset
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

type Fact struct {
	Text string

	Query string
}

var Facts = []Fact{
	NumberedFact(1),
	NumberedFact(2),
	NumberedFact(3),
}

func NumberedFact(n int) Fact {
	tag := fmt.Sprintf("LKSP%04d", n)
	return Fact{
		Text: fmt.Sprintf("Reference %s: the Larkspur reading room closes at 21:%02d on the "+
			"second Tuesday of the month, and the night desk is on +1 212 555 %04d; "+
			"see https://larkspur.example/hours-2026/%d.", tag, n%60, 1000+n, n),
		Query: tag + " Larkspur",
	}
}

const AbsentQuery = "hydrofoil settlement quarterly"

var FactWords = []string{
	"larkspur", "lksp", "hydrofoil", "settlement", "quarterly", "reference",
	"tuesday", "hours-2026",
}

func Line(turn string, chars, factAt int) string {
	return fmt.Sprintf("turn=%s chars=%d est_tokens=%d fact_at=%d",
		turn, chars, (chars+3)/4, factAt)
}

func LastParagraph(body string) string {
	trimmed := strings.TrimRight(body, "\n")
	if at := strings.LastIndex(trimmed, Separator); at >= 0 {
		return trimmed[at+len(Separator):]
	}
	return trimmed
}
