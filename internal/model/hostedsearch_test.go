package model

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func hostedFrames(action string) []string {
	return []string{
		`{"type":"response.output_item.done","item":{"type":"web_search_call",` +
			`"id":"ws_1","status":"completed","action":` + action + `}}`,
		`{"type":"response.output_text.delta","delta":"The suite is £420."}`,
		`{"type":"response.output_item.done","item":{"type":"message","role":"assistant",` +
			`"content":[{"type":"output_text","text":"The suite is £420.","annotations":[` +
			`{"type":"url_citation","url":"https://conrad.example/suites","title":"Suites"},` +
			`{"type":"url_citation","url":"https://booking.example/conrad","title":"Rates"}]}]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna","usage":{"input_tokens":900,"output_tokens":12}}}`,
	}
}

func searching(t *testing.T, frames []string) ModelOutput {
	t.Helper()
	clearEnv(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, frame := range frames {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}
	out, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "what does the Conrad suite cost"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCodexReportsWhatTheHostedSearchSearchedFor(t *testing.T) {
	out := searching(t, hostedFrames(`{"type":"search","query":"conrad suite rate"}`))

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want one", out.Searches)
	}
	if out.Searches[0].Query != "conrad suite rate" {
		t.Errorf("query = %q", out.Searches[0].Query)
	}
	want := []string{"https://conrad.example/suites", "https://booking.example/conrad"}
	if len(out.Searches[0].CitedURLs()) != len(want) {
		t.Fatalf("sources = %+v, want %+v", out.Searches[0].CitedURLs(), want)
	}
	for i, url := range want {
		if out.Searches[0].CitedURLs()[i] != url {
			t.Errorf("source %d = %q, want %q", i, out.Searches[0].CitedURLs()[i], url)
		}
	}

	if out.Text != "The suite is £420." {
		t.Errorf("text = %q", out.Text)
	}
}

func TestASearchWithoutAQueryIsStillOnTheRecord(t *testing.T) {
	out := searching(t, hostedFrames(`{"type":"search"}`))

	if len(out.Searches) != 1 || out.Searches[0].Query != "" {
		t.Fatalf("searches = %+v, want one with no query", out.Searches)
	}
	if len(out.Searches[0].CitedURLs()) != 2 {
		t.Errorf("sources = %+v", out.Searches[0].CitedURLs())
	}
}

func TestTheCodexProviderCarriesAHostedSearch(t *testing.T) {
	if !HasWebSearch(&CodexOAuthProvider{}) {
		t.Error("codex-oauth does not report its hosted search")
	}
	if HasWebSearch(NewOpenAICompatibleProvider("k", "https://example.invalid")) {
		t.Error("an openai-compatible endpoint reports a search inside the turn")
	}
	if HasWebSearch(NewMock()) {
		t.Error("the plain mock reports a hosted search")
	}
	hosted := NewMock()
	hosted.Hosted = true
	if !HasWebSearch(hosted) {
		t.Error("the hosted mock does not report one")
	}
}

func TestAHostedSearchCarriesItsResultsAndEveryPageItRead(t *testing.T) {
	action := `{"type":"search","queries":["conrad suite rate"],` +
		`"sources":[{"type":"url","url":"https://conrad.example/suites"},` +
		`{"type":"url","url":"https://hotels.example/conrad"}]}`
	frames := hostedFrames(action)
	frames[0] = `{"type":"response.output_item.done","item":{"type":"web_search_call",` +
		`"id":"ws_1","status":"completed","action":` + action + `,"results":[` +
		`{"type":"text_result","title":"Suites","url":"https://conrad.example/suites",` +
		`"snippet":"` + string(citationOpen) + `cite` + string(citationSep) +
		`turn0search0` + string(citationClose) + ` The suite is £420 a night."},` +
		`{"type":"text_result","title":"Conrad","url":"https://hotels.example/conrad",` +
		`"snippet":"From £399."}]}}`
	out := searching(t, frames)

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want one", out.Searches)
	}
	search := out.Searches[0]
	if search.Action != "search" {
		t.Errorf("action = %q, want the backend's own word", search.Action)
	}

	if search.Query != "conrad suite rate" || len(search.Queries) != 1 {
		t.Errorf("query = %q, queries = %v", search.Query, search.Queries)
	}
	if len(search.Retrieved) != 2 || search.Retrieved[1] != "https://hotels.example/conrad" {
		t.Errorf("retrieved = %v, want both pages the search read", search.Retrieved)
	}
	if len(search.Results) != 2 {
		t.Fatalf("results = %+v, want both", search.Results)
	}
	if search.Results[0].Snippet != "The suite is £420 a night." ||
		search.Results[0].Title != "Suites" {
		t.Errorf("first result = %+v", search.Results[0])
	}

	if len(search.Cited) != 2 || search.Cited[0].Title != "Suites" {
		t.Errorf("cited = %+v", search.Cited)
	}
}

func TestReadingAPageIsOnTheRecordAsTheActionItIs(t *testing.T) {
	out := searching(t, hostedFrames(
		`{"type":"open_page","url":"https://conrad.example/suites"}`))

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want one", out.Searches)
	}
	if out.Searches[0].Action != "open_page" {
		t.Errorf("action = %q", out.Searches[0].Action)
	}
	if out.Searches[0].URL != "https://conrad.example/suites" {
		t.Errorf("url = %q", out.Searches[0].URL)
	}
	if out.Searches[0].Query != "" {
		t.Errorf("query = %q, want none: nothing was searched for", out.Searches[0].Query)
	}
}

func TestTheRequestAsksForWhatAHostedSearchRead(t *testing.T) {
	body := BuildCodexOAuthRequest(ModelInput{System: "s", User: "u", WebSearch: true}, "gpt-5.6-terra")
	want := map[string]bool{
		"reasoning.encrypted_content":    false,
		"web_search_call.results":        false,
		"web_search_call.action.sources": false,
	}
	for _, include := range body.Include {
		if _, named := want[include]; !named {
			t.Errorf("include %q is not one of ours", include)
			continue
		}
		want[include] = true
	}
	for include, sent := range want {
		if !sent {
			t.Errorf("include %q is not asked for", include)
		}
	}
}

const completedSearchItem = `{"type":"web_search_call","id":"ws_1","status":"completed",` +
	`"action":{"type":"search","query":"conrad suite rate",` +
	`"sources":[{"type":"url","url":"https://conrad.example/suites"}]},` +
	`"results":[{"type":"text_result","title":"Suites",` +
	`"url":"https://conrad.example/suites","snippet":"The suite is £420 a night."}]}`

const runningSearchItem = `{"type":"web_search_call","id":"ws_1","status":"in_progress",` +
	`"action":{"type":"search","query":"conrad suite rate"},"results":null}`

func carriedFrames() []string {
	return []string{
		`{"type":"response.output_item.added","item":` + runningSearchItem + `}`,
		`{"type":"response.output_item.done","item":` + completedSearchItem + `}`,
		`{"type":"response.output_text.delta","delta":"The suite is £420."}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna","output":[` + completedSearchItem + `],` +
			`"usage":{"input_tokens":900,"output_tokens":12}}}`,
	}
}

func TestACompletedHostedSearchRidesBackIntoTheNextTurn(t *testing.T) {
	out := searching(t, carriedFrames())

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want the one the turn ran", out.Searches)
	}
	if len(out.Carry) != 1 {
		t.Fatalf("carry = %d items, want the completed search", len(out.Carry))
	}
	if string(out.Carry[0]) != completedSearchItem {
		t.Errorf("the carried search is not the item the backend sent:\n%s", out.Carry[0])
	}
}

func TestOnlyTheFinishedSearchIsCarried(t *testing.T) {
	frames := carriedFrames()
	frames[1] = `{"type":"response.output_item.done","item":` + runningSearchItem + `}`
	frames[3] = `{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
		`"model":"gpt-5.6-luna","usage":{"input_tokens":900,"output_tokens":12}}}`
	out := searching(t, frames)

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want the one the turn ran", out.Searches)
	}
	if len(out.Carry) != 0 {
		t.Errorf("carry = %s, want nothing: the search had not finished", out.Carry)
	}
}

func TestASearchThatOnlyTheFinalOutputCarriesIsKeptOnce(t *testing.T) {
	out := searching(t, []string{
		`{"type":"response.output_item.added","item":` + runningSearchItem + `}`,
		`{"type":"response.output_text.delta","delta":"The suite is £420."}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna","output":[` + completedSearchItem + `],` +
			`"usage":{"input_tokens":900,"output_tokens":12}}}`,
	})

	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want the one the turn ran", out.Searches)
	}
	if len(out.Carry) != 1 || string(out.Carry[0]) != completedSearchItem {
		t.Fatalf("carry = %s, want the completed search once", out.Carry)
	}
}

func TestTheSameSearchItemIsCarriedOnce(t *testing.T) {
	var out ModelOutput
	out.readOutputItem([]byte(completedSearchItem))
	out.readOutputItem([]byte(completedSearchItem))

	if len(out.Carry) != 1 {
		t.Fatalf("carry = %d items, want the search once", len(out.Carry))
	}
}

func TestACarriedSearchGoesBackAsTheItemItWas(t *testing.T) {
	out := searching(t, carriedFrames())

	items := []Item{UserItem("what does the Conrad suite cost")}
	for _, carried := range out.Carry {
		items = append(items, Item{Opaque: carried})
	}
	stored, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var back []Item
	if err := json.Unmarshal(stored, &back); err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 {
		t.Fatalf("%d items came back out of the window, want two", len(back))
	}
	if len(back[0].Opaque) != 0 {
		t.Errorf("the message came back as %d bytes of opaque payload: %s",
			len(back[0].Opaque), back[0].Opaque)
	}
	if string(back[1].Opaque) != completedSearchItem {
		t.Fatalf("the window changed the carried search:\n%s", back[1].Opaque)
	}

	sent, err := json.Marshal(BuildCodexOAuthRequest(
		ModelInput{System: "s", Items: back, WebSearch: true}, "gpt-5.6-terra"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sent), completedSearchItem) {
		t.Errorf("the next request does not hand the search back:\n%s", sent)
	}
}
