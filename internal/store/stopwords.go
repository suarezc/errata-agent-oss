package store

import "strings"

// stopWords is the NLTK English stop-word list without its apostrophe forms,
// taken whole and untuned.
var stopWords = map[string]bool{}

func init() {
	for _, word := range strings.Fields(`i me my myself we our ours ourselves you your yours
		yourself yourselves he him his himself she her hers herself it its itself they them
		their theirs themselves what which who whom this that these those am is are was were
		be been being have has had having do does did doing a an the and but if or because as
		until while of at by for with about against between into through during before after
		above below to from up down in out on off over under again further then once here
		there when where why how all any both each few more most other some such no nor not
		only own same so than too very s t can will just don should now d ll m o re ve y ain
		aren couldn didn doesn hadn hasn haven isn ma mightn mustn needn shan shouldn wasn
		weren won wouldn`) {
		stopWords[word] = true
	}
}

// WithoutStopWords drops the stop words, unless the query holds nothing else.
func WithoutStopWords(words []string) []string {
	kept := []string{}
	for _, word := range words {
		if !stopWords[strings.ToLower(strings.TrimSpace(word))] {
			kept = append(kept, word)
		}
	}
	if len(kept) == 0 {
		return words
	}
	return kept
}
