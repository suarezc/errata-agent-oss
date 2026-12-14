package tools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const braveFixture = `{
  "query": {"original": "kyoto ryokan"},
  "mixed": {"main": [{"type": "web", "index": 0}]},
  "news": {"results": [
    {"title": "A ryokan reopens", "url": "https://news.example/1",
     "description": "After two years.", "age": "2026-03-01T06:00:00"}
  ]},
  "videos": {"results": [
    {"title": "A tour", "url": "https://video.example/v", "description": "Two minutes."}
  ]},
  "faq": {"results": [
    {"question": "What is a ryokan?", "answer": "A Japanese inn.", "url": "https://faq.example/q"}
  ]},
  "infobox": {"results": [
    {"title": "Ryokan", "url": "https://info.example/r", "long_desc": "An inn with tatami."}
  ]},
  "web": {"results": [
    {"title": "Ryokan <strong>Kyoto</strong>", "url": "https://www.one.example/a?utm_source=brave",
     "description": "A room\nwith  a garden.", "page_age": "2026-02-11T09:30:00"},
    {"title": "Two", "url": "https://two.example/b", "description": "The second one."},
    {"title": "Three", "url": "https://three.example/c", "description": "The third one."}
  ]}
}`

func TestBraveSearchSendsTheQueryAndLinesUpTheResults(t *testing.T) {
	const key = "sk-test-not-a-real-token"
	var gotToken, gotAccept, gotQuery, gotCount string
	calls := 0
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotToken = r.Header.Get("X-Subscription-Token")
		gotAccept = r.Header.Get("Accept")
		gotQuery = r.URL.Query().Get("q")
		gotCount = r.URL.Query().Get("count")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(braveFixture))
	}))
	defer brave.Close()

	out, err := BraveWeb{Key: key, Endpoint: brave.URL, HTTP: brave.Client()}.
		Search(context.Background(), "  kyoto ryokan  ")
	if err != nil {
		t.Fatalf("schema.Search: %v", err)
	}
	if calls != 1 {
		t.Errorf("Brave was asked %d times, want once", calls)
	}
	if gotToken != key {
		t.Errorf("X-Subscription-Token = %q, want the key", gotToken)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept = %q, want application/json", gotAccept)
	}
	if gotQuery != "kyoto ryokan" {
		t.Errorf("q = %q, want the trimmed query", gotQuery)
	}
	if gotCount != "8" {
		t.Errorf("count = %q, want 8", gotCount)
	}
	want := `{"query":"kyoto ryokan","results":[` +
		`{"url":"https://www.one.example/a","site":"one.example","title":"Ryokan Kyoto",` +
		`"published":"2026-02-11","excerpt":"A room with a garden."},` +
		`{"url":"https://two.example/b","site":"two.example","title":"Two","excerpt":"The second one."},` +
		`{"url":"https://three.example/c","site":"three.example","title":"Three","excerpt":"The third one."},` +
		`{"url":"https://news.example/1","site":"news.example","title":"A ryokan reopens",` +
		`"published":"2026-03-01","excerpt":"[news] After two years."},` +
		`{"url":"https://video.example/v","site":"video.example","title":"A tour",` +
		`"excerpt":"[videos] Two minutes."},` +
		`{"url":"https://faq.example/q","site":"faq.example","title":"What is a ryokan?",` +
		`"excerpt":"[faq] A Japanese inn."},` +
		`{"url":"https://info.example/r","site":"info.example","title":"Ryokan",` +
		`"excerpt":"[infobox] An inn with tatami."}]}`
	if out != want {
		t.Errorf("the search answered\n%s\nwant\n%s", out, want)
	}
	if strings.Count(out, `"published"`) != 2 {
		t.Errorf("a result Brave gave no date for carries a published key: %s", out)
	}
}

func TestBraveSaysWhatItCouldNotList(t *testing.T) {
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"web": {"results": [
		  {"title": "One", "url": "https://one.example/a", "description": "The one."}
		]}, "infobox": {"results": [{"title": "Kyoto", "long_desc": "A city."}]}}`))
	}))
	defer brave.Close()

	out, err := BraveWeb{Key: "k", Endpoint: brave.URL, HTTP: brave.Client()}.
		Search(context.Background(), "kyoto")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, want := range []string{`"note":"[1 result`, "no address"} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer does not say what it could not list (%q): %s", want, out)
		}
	}
}

func TestBraveSearchWithNoResultsSaysNothingCameBack(t *testing.T) {
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"web": {"results": []}}`))
	}))
	defer brave.Close()

	_, err := BraveWeb{Key: "k", Endpoint: brave.URL, HTTP: brave.Client()}.
		Search(context.Background(), "nothing at all")
	if !errors.Is(err, errNothingBack) {
		t.Errorf("empty results answered %v, want errNothingBack", err)
	}
}

func TestBraveRateLimitIsNamedAndTheKeyIsNot(t *testing.T) {
	const key = "sk-test-not-a-real-token"
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error": {"code": "RATE_LIMITED", "detail": "too many requests"}}`))
	}))
	defer brave.Close()

	_, err := BraveWeb{Key: key, Endpoint: brave.URL, HTTP: brave.Client()}.
		Search(context.Background(), "kyoto ryokan")
	if err == nil {
		t.Fatal("a 429 answered no error")
	}
	said := err.Error()
	for _, want := range []string{"429", "rate limit", "RATE_LIMITED"} {
		if !strings.Contains(said, want) {
			t.Errorf("the refusal %q does not name %q", said, want)
		}
	}
	if strings.Contains(said, key) {
		t.Error("the refusal carries the key")
	}
}

func TestBraveSearchWithNoQueryAsksNobody(t *testing.T) {
	asked := false
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = true
	}))
	defer brave.Close()

	_, err := BraveWeb{Key: "k", Endpoint: brave.URL, HTTP: brave.Client()}.
		Search(context.Background(), "   ")
	if !errors.Is(err, errEmptyQuery) {
		t.Errorf("an empty query answered %v, want errEmptyQuery", err)
	}
	if asked {
		t.Error("an empty query was sent to Brave")
	}
}

func TestTheIndexIsConfiguredOnlyWhereTheKeyIs(t *testing.T) {
	t.Setenv(EnvBraveKey, "sk-test-not-a-real-token")
	switch w := ConfiguredIndex().(type) {
	case BraveWeb:
		if w.Key != "sk-test-not-a-real-token" {
			t.Error("the index was built without the key")
		}
		if name := w.Name(); name != "brave" {
			t.Errorf("Name = %q, want brave", name)
		}
	default:
		t.Errorf("with the key set the index is %T, want BraveWeb", w)
	}

	t.Setenv(EnvBraveKey, "")
	if w := ConfiguredIndex(); w != nil {
		t.Errorf("with no key the index is %T, want none", w)
	}
}

func TestBravePageAgeBecomesThePublishedDate(t *testing.T) {
	for _, c := range []struct {
		name string
		age  string
		want string
	}{
		{"a timestamp", "2026-02-11T09:30:00", "2026-02-11"},
		{"a bare date", "2026-02-11", "2026-02-11"},
		{"not a date", "3 days ago", ""},
		{"absent", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := braveDate(c.age); got != c.want {
				t.Errorf("braveDate(%q) = %q, want %q", c.age, got, c.want)
			}
		})
	}
}
