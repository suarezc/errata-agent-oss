package tools

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	TranscriptHits    = 10
	TranscriptHitsMax = 25
)

func SearchTranscriptsCall(db *store.Store, args json.RawMessage) string {
	var in schema.SearchTranscriptsArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.SearchTranscriptsResult{
				Status: schema.StatusRefused, Reason: schema.ReasonBadArguments,
				Detail: err.Error()})
		}
	}
	return SearchTheTranscripts(db, in)
}

func SearchTheTranscripts(db *store.Store, in schema.SearchTranscriptsArgs) string {
	words := terms(in.Query)
	if len(words) == 0 {
		return schema.Answer(schema.SearchTranscriptsResult{
			Status: schema.StatusRefused, Reason: schema.ReasonNothingGiven})
	}
	limit := in.Limit
	if limit <= 0 {
		limit = TranscriptHits
	}
	if limit > TranscriptHitsMax {
		limit = TranscriptHitsMax
	}
	found, err := db.SearchTranscripts(words, in.TaskID, in.StepID, 0)
	if err != nil {
		return schema.Answer(schema.SearchTranscriptsResult{
			Status: schema.StatusError, Reason: schema.ReasonStoreError,
			Detail: err.Error()})
	}
	pages, err := db.SearchPages(words, in.TaskID, in.StepID, 0)
	if err != nil {
		return schema.Answer(schema.SearchTranscriptsResult{
			Status: schema.StatusError, Reason: schema.ReasonStoreError,
			Detail: err.Error()})
	}
	shown := found
	if len(shown) > limit {
		shown = shown[:limit]
	}
	shownPages := pages
	if len(shownPages) > limit {
		shownPages = shownPages[:limit]
	}
	out := schema.SearchTranscriptsResult{
		Status: schema.StatusOK,
		Task:   strings.TrimSpace(in.TaskID), Step: strings.TrimSpace(in.StepID),
		Found: len(found), Shown: len(shown),
		PagesFound: len(pages), PagesShown: len(shownPages),
	}
	if len(shown) < len(found) || len(shownPages) < len(pages) {
		out.Status = schema.StatusCut
	}
	for _, hit := range shown {
		out.Lines = append(out.Lines, schema.TranscriptLine{
			Task: strings.TrimSpace(hit.TaskID), Step: strings.TrimSpace(hit.StepID),
			Log: transcriptLog(hit), N: hit.N, Kind: hit.Kind,
			Seat: strings.TrimSpace(hit.Seat), Tool: strings.TrimSpace(hit.Tool),
			At: hit.At, Text: window(oneLine(hit.Text), words, PassageChars),
		})
	}
	for _, hit := range shownPages {
		out.Pages = append(out.Pages, schema.PageHit{
			ID: hit.ID, Title: hit.Title, URL: hit.URL, Read: hit.Read,
			Task: strings.TrimSpace(hit.TaskID), Step: strings.TrimSpace(hit.StepID),
			Text: pageWindow(oneLine(hit.Text), store.WithoutStopWords(words), PassageChars),
		})
	}
	return schema.Answer(out)
}

// pageWindow cuts n runes of a page piece where the most distinct query words
// fall, earliest first. A word counts only where a word starts, and a word of
// three letters or fewer only whole, as store.SearchPages matches them.
func pageWindow(text string, words []string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	type spot struct{ at, word int }
	var spots []spot
	for w, word := range words {
		target := []rune(word)
		for i := 0; i+len(target) <= len(lower); i++ {
			end := i + len(target)
			if i > 0 && wordRune(lower[i-1]) || string(lower[i:end]) != word ||
				len(target) <= 3 && end < len(lower) && wordRune(lower[end]) {
				continue
			}
			spots = append(spots, spot{i, w})
		}
	}
	if len(spots) == 0 {
		return window(text, words, n)
	}
	sort.Slice(spots, func(i, j int) bool { return spots[i].at < spots[j].at })
	best, most := spots[0].at, 0
	for i, first := range spots {
		seen := map[int]bool{}
		for _, next := range spots[i:] {
			if next.at >= first.at+n-windowLead {
				break
			}
			seen[next.word] = true
		}
		if len(seen) > most {
			best, most = first.at, len(seen)
		}
	}
	return windowAt(runes, best, n)
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func transcriptLog(hit store.TranscriptHit) string {
	if strings.TrimSpace(hit.StepID) != "" {
		return ""
	}
	return hit.Log
}
