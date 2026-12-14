package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func aSavedPage(t *testing.T, s *store.Store, taskID, stepID, title, url, body string) store.Artifact {
	t.Helper()
	a, err := s.AddArtifact(store.ArtifactInput{
		TaskID: taskID, StepID: stepID, Kind: store.KindSource, Title: title,
		Body: body,
		Meta: store.WithSources(map[string]any{"url": url}, []store.Source{
			{URL: url, Retrieved: "2026-09-28T00:00:00Z"},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A long saved page's text goes past what a transcript line holds
// (store.TranscriptTextCap, 8,192 characters); page_fts holds it with no cut,
// so a word only past that offset is found here and not in search_record,
// which only holds a page's title and address.
func TestALongPageIsFoundByTranscriptsPastTheRecordsCut(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.CreateTask("read the long guide", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Open the guide", Brief: "read it"})
	if err != nil {
		t.Fatal(err)
	}
	filler := strings.Repeat("the quick brown fox jumps over the lazy dog. ", 200)
	if len(filler) <= 8192 {
		t.Fatalf("filler is %d characters, want more than 8192", len(filler))
	}
	body := filler + "The gribblewort census landed at 4,412 this spring."
	page := aSavedPage(t, s, task.ID, step.ID, "The long guide", "https://example.com/long", body)

	set := &Set{Store: s, TaskID: task.ID, StepID: step.ID}
	recordOut, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"gribblewort"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(recordOut, page.ID) {
		t.Errorf("search_record found the page by a word only in its body: %s", recordOut)
	}

	transOut, err := set.Call(context.Background(), schema.SearchTranscripts,
		[]byte(`{"query":"gribblewort"}`))
	if err != nil {
		t.Fatal(err)
	}
	answer := transcripts(t, transOut)
	if answer.PagesFound != 1 || len(answer.Pages) != 1 {
		t.Fatalf("search_transcripts did not find the page: %s", transOut)
	}
	hit := answer.Pages[0]
	if hit.ID != page.ID || hit.Title != "The long guide" ||
		hit.URL != "https://example.com/long" || hit.Task != task.ID || hit.Step != step.ID {
		t.Errorf("the page hit's fields are wrong: %+v", hit)
	}
	if !strings.Contains(hit.Text, "gribblewort") {
		t.Errorf("the page hit's text does not carry the match: %q", hit.Text)
	}

	whole, err := set.Run(context.Background(), schema.Read, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whole, "gribblewort") {
		t.Errorf("read under the page hit's id does not answer with its text: %s", whole)
	}
}

func TestThePageSearchIsScopedByTaskAndStep(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first, err := s.CreateTask("first task", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateTask("second task", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	stepA, err := s.AddStep(store.StepInput{
		TaskID: first.ID, Kind: store.KindWorker, Title: "A", Brief: "a"})
	if err != nil {
		t.Fatal(err)
	}
	stepB, err := s.AddStep(store.StepInput{
		TaskID: second.ID, Kind: store.KindWorker, Title: "B", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	aSavedPage(t, s, first.ID, stepA.ID, "Zamboni page one", "https://example.com/one",
		"a page about zamboni resurfacing schedules")
	aSavedPage(t, s, second.ID, stepB.ID, "Zamboni page two", "https://example.com/two",
		"another page about zamboni maintenance")

	out := SearchTheTranscripts(s, schema.SearchTranscriptsArgs{Query: "zamboni", TaskID: first.ID})
	answer := transcripts(t, out)
	if answer.PagesFound != 1 || len(answer.Pages) != 1 || answer.Pages[0].Task != first.ID {
		t.Errorf("a task-scoped page search reached the other task: %s", out)
	}

	out = SearchTheTranscripts(s, schema.SearchTranscriptsArgs{Query: "zamboni", StepID: stepB.ID})
	answer = transcripts(t, out)
	if answer.PagesFound != 1 || len(answer.Pages) != 1 || answer.Pages[0].Step != stepB.ID {
		t.Errorf("a step-scoped page search reached the other step: %s", out)
	}
}

// A saved page's read result, page hit and record hit carry the address it
// was read from; a document with no stored address carries no url key.
func TestAPagesAddressComesBackWhereverThePageDoes(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const url = "https://example.com/quokka-hours"
	page := aSavedPage(t, s, "", "", "Quokka island hours", url,
		"The quokka ferry leaves at nine every morning.")
	plain, err := s.AddArtifact(store.ArtifactInput{
		Kind: store.KindSource, Title: "Quokka notes",
		Body: "Notes the owner gave about the quokka ferry.",
	})
	if err != nil {
		t.Fatal(err)
	}
	set := &Set{Store: s}

	fields := func(out string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	read, err := set.Run(context.Background(), schema.Read, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := fields(read)["url"]; got != url {
		t.Errorf("read of a saved page gave url %v: %s", got, read)
	}
	read, err = set.Run(context.Background(), schema.Read, plain.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := fields(read)["url"]; has {
		t.Errorf("read of a document with no address gave a url: %s", read)
	}

	answer := transcripts(t, SearchTheTranscripts(s, schema.SearchTranscriptsArgs{Query: "quokka ferry"}))
	byID := map[string]schema.PageHit{}
	for _, hit := range answer.Pages {
		byID[hit.ID] = hit
	}
	if hit, found := byID[page.ID]; !found || hit.URL != url {
		t.Errorf("the saved page's hit is %+v, want url %s", hit, url)
	}
	if hit, found := byID[plain.ID]; !found || hit.URL != "" {
		t.Errorf("the plain document's hit is %+v, want no url", hit)
	}

	out := SearchTheRecord(context.Background(), s, schema.SearchRecordArgs{Query: "quokka"})
	var record schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &record); err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, hit := range record.Hits {
		urls[hit.ID] = hit.URL
	}
	if got, found := urls[page.ID]; !found || got != url {
		t.Errorf("search_record's hit for the saved page has url %q: %s", got, out)
	}
	if got, found := urls[plain.ID]; !found || got != "" {
		t.Errorf("search_record's hit for the plain document has url %q: %s", got, out)
	}
}

// A long hotel page with headings is searched by piece: "spa pool" finds the
// one short line about the pool, the hit's text is that line, and the page
// comes back once, from its best piece, though other pieces match too.
func TestAPageHitShowsTheMatchingPieceOfALongPage(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var b strings.Builder
	b.WriteString("# Harbour Hotel FAQ\n\n")
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&b, "## Question %d\n\n", i)
		for j := 0; j < 12; j++ {
			fmt.Fprintf(&b, "Our spacious rooms on floor %d have sparkling views and space for luggage item %d. ", i, j)
		}
		b.WriteString("\n\n")
	}
	b.WriteString("## Wellness\n\nThe spa is open daily from nine. We do not have an onsite pool.\n\n")
	for i := 8; i < 12; i++ {
		fmt.Fprintf(&b, "## Question %d\n\n", i)
		for j := 0; j < 12; j++ {
			fmt.Fprintf(&b, "Breakfast on floor %d is served with the spa menu option %d. ", i, j)
		}
		b.WriteString("\n\n")
	}
	body := strings.TrimSpace(b.String())
	page := aSavedPage(t, s, "", "", "Harbour Hotel FAQ", "https://example.com/faq", body)

	answer := transcripts(t, SearchTheTranscripts(s, schema.SearchTranscriptsArgs{Query: "spa pool"}))
	if answer.PagesFound != 1 || len(answer.Pages) != 1 {
		t.Fatalf("the page came back %d times, want once: %+v", answer.PagesFound, answer.Pages)
	}
	hit := answer.Pages[0]
	if hit.ID != page.ID || hit.URL != "https://example.com/faq" {
		t.Errorf("the page hit is %+v", hit)
	}
	if !strings.Contains(hit.Text, "We do not have an onsite pool.") {
		t.Errorf("the page hit's text is not the pool line: %q", hit.Text)
	}

	whole := ReadRecord(s, page.ID, nil)
	var read schema.ReadResult
	if err := json.Unmarshal([]byte(whole), &read); err != nil {
		t.Fatal(err)
	}
	if read.Text != body {
		t.Errorf("read under the page hit's id did not answer the whole page (%d of %d characters)",
			len(read.Text), len(body))
	}
}
