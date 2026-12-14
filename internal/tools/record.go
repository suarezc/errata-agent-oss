package tools

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const EventSiteNoted = "site.noted"

const RecordHits = 10

const PassageChars = 300

func SearchRecordCall(ctx context.Context, db *store.Store, args json.RawMessage) string {
	var in schema.SearchRecordArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.SearchRecordResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return SearchTheRecord(ctx, db, in)
}

func SearchTheRecord(ctx context.Context, db *store.Store, in schema.SearchRecordArgs) string {
	refused := func(reason, detail string) string {
		return schema.Answer(schema.SearchRecordResult{Status: schema.StatusRefused,
			Reason: reason, Detail: detail})
	}
	words := terms(in.Query)
	order := strings.ToLower(strings.TrimSpace(in.Order))
	switch order {
	case "", store.OrderOldest, store.OrderNewest:
	default:
		return refused(schema.ReasonBadArguments, "order is oldest, newest or null")
	}
	if len(words) == 0 && order == "" {
		return refused(schema.ReasonNothingGiven, "")
	}
	if in.Page < 0 {
		return refused(schema.ReasonBadArguments, "page is 1 or more")
	}
	from := (max(in.Page, 1) - 1) * RecordHits
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	switch scope {
	case "", schema.ScopeWork, schema.ScopeConversation:
	default:
		return refused(schema.ReasonBadArguments, "scope is work, conversation or null")
	}
	task := strings.TrimSpace(in.Task)
	if task != "" {
		task = db.ResolveID(task)
	}
	zone := zoneOf(OwnerZone(db))
	since, err := recordTime(in.Since, zone, false)
	if err != nil {
		return refused(schema.ReasonBadArguments, "since "+err.Error())
	}
	until, err := recordTime(in.Until, zone, true)
	if err != nil {
		return refused(schema.ReasonBadArguments, "until "+err.Error())
	}
	query := store.SearchQuery{Text: strings.TrimSpace(in.Query), Words: words, Scope: scope,
		Task: task, Since: since, Until: until, Recency: store.RecencyWeight}
	var found store.SearchAnswer
	var shown []store.RecordHit
	total := 0
	if order != "" {
		shown, total, err = db.Timeline(query, order == store.OrderNewest, from, RecordHits)
	} else {
		found, err = db.Search(ctx, query)
		total = len(found.Hits)
		shown = found.Hits[min(from, total):min(from+RecordHits, total)]
	}
	if err != nil {
		return schema.Answer(schema.SearchRecordResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	out := schema.SearchRecordResult{Status: schema.StatusOK, Found: total, Shown: len(shown)}
	if from+len(shown) < total {
		out.Status = schema.StatusCut
	}
	for _, subject := range found.Subjects {
		out.Subjects = append(out.Subjects, schema.RecordSubject{
			ID: subject.ID, Title: oneLine(subject.Title),
			Passage: window(oneLine(subject.Body), words, PassageChars),
		})
	}
	documents := []string{}
	for _, hit := range shown {
		if hit.Kind == store.RecordDocument {
			documents = append(documents, hit.ID)
		}
	}
	urls, err := db.PageURLs(documents)
	if err != nil {
		return schema.Answer(schema.SearchRecordResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	for _, hit := range shown {
		id := hit.ID
		if id == store.RecordMessage {
			id = hit.Key()
		}
		out.Hits = append(out.Hits, schema.RecordHit{
			ID: id, Kind: hit.Kind, Task: strings.TrimSpace(hit.TaskID),
			Title: oneLine(hit.Title), At: hit.At, Read: hit.Retrieved, URL: urls[hit.ID],
			Passage: window(oneLine(hit.Body), words, PassageChars),
		})
	}
	return schema.Answer(out)
}

// recordTime reads a date or a full time as a record stamp. A date ends the
// window at the end of that day when it is the window's end.
func recordTime(raw string, zone *time.Location, end bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	at, err := calendarTime(raw, zone, time.Time{})
	if err != nil {
		return "", err
	}
	if _, full := time.Parse(time.RFC3339, raw); end && full != nil {
		at = at.AddDate(0, 0, 1).Add(-time.Millisecond)
	}
	return store.Stamp(at), nil
}

func window(passage string, words []string, n int) string {
	runes := []rune(passage)
	if len(runes) <= n {
		return passage
	}

	at, lower := len(runes), strings.ToLower(passage)
	for _, word := range words {
		if i := strings.Index(lower, word); i >= 0 {
			at = min(at, len([]rune(passage[:i])))
		}
	}
	if at == len(runes) {
		at = 0
	}
	return windowAt(runes, at, n)
}

const windowLead = 60

// windowAt cuts n runes that start a little before at, with an ellipsis on
// each cut side.
func windowAt(runes []rune, at, n int) string {
	if len(runes) <= n {
		return string(runes)
	}
	start := max(at-windowLead, 0)
	end := min(start+n, len(runes))
	start = max(end-n, 0)
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
