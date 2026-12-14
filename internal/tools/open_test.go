package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func site(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/hours", func(w http.ResponseWriter, r *http.Request) {

		if cookie := r.Header.Get("Cookie"); cookie != "" {
			t.Errorf("the open sent a cookie: %q", cookie)
		}
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Errorf("the open sent credentials: %q", auth)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, savedPage)
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/moved-again", http.StatusFound)
	})
	mux.HandleFunc("/moved-again", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hours", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/app", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><div id="root"></div>`+
			`<noscript>JavaScript is required to use this site.</noscript>`+
			`<script src="/app.js"></script></body></html>`)
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><h1>Sign in</h1><form>`+
			`<input name="email" type="email"><input name="pw" type="password">`+
			`<button>Continue</button></form></body></html>`)
	})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no such page", http.StatusNotFound)
	})
	mux.HandleFunc("/no", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "go away", http.StatusForbidden)
	})
	mux.HandleFunc("/notes.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "the whole of the note, as it stands")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, "too late")
	})
	mux.HandleFunc("/long", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		for written := 0; written < OpenMaxBytes+4096; written += 64 {
			fmt.Fprint(w, strings.Repeat("x", 63)+"\n")
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func opened(t *testing.T, set *Set, address string) string {
	t.Helper()
	out, err := set.Call(context.Background(), schema.Open,
		[]byte(fmt.Sprintf(`{"url":%q}`, address)))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func openedResult(t *testing.T, set *Set, address string) schema.OpenResult {
	t.Helper()
	var answer schema.OpenResult
	if err := json.Unmarshal([]byte(opened(t, set, address)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestAnOpenedPageIsASourceSearchAndFetchCanRead(t *testing.T) {
	set, task := setup(t)
	server := site(t)
	out := openedResult(t, set, server.URL+"/hours")

	if out.Title != "The Larkspur library — hours" || out.Kind != "html" {
		t.Errorf("the answer does not say what the page is:\n%+v", out)
	}
	if !strings.Contains(out.Text, "The reading room is open to anyone with a card") {
		t.Errorf("the answer carries none of the page:\n%+v", out)
	}

	artifacts, err := set.Store.ListArtifacts(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	page := store.Artifact{}
	for _, a := range artifacts {
		if a.Kind == store.KindSource && strings.Contains(a.Title, "Larkspur") {
			page = a
		}
	}
	if page.ID == "" {
		t.Fatal("the opened page was not stored as a source of the task")
	}
	if out.Artifact != page.ID {
		t.Errorf("the answer does not name the artifact %s:\n%+v", page.ID, out)
	}
	if url, _ := page.Meta["url"].(string); url != server.URL+"/hours" {
		t.Errorf("the source does not say where it was read: %v", page.Meta)
	}
	// A saved page's body is not word-indexed: the
	// query finds the page by its title, not by "Saturday" inside it.
	found, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"library hours","task":"`+task.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, page.ID) {
		t.Errorf("search_record does not reach the opened page:\n%s", found)
	}
	if strings.Contains(found, "Saturday, 10 to 4") {
		t.Errorf("search_record answered with the opened page's body:\n%s", found)
	}
	whole, err := set.Run(context.Background(), schema.Read, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whole, "Map room") {
		t.Errorf("read does not answer with the opened page:\n%s", whole)
	}

	events, err := set.Store.EventsForTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, event := range events {
		if event.Type != EventPageOpened {
			continue
		}
		said = true
		for _, want := range []string{`"kind":"html"`, `"http":200`, `"chars":`} {
			if !strings.Contains(string(event.Payload), want) {
				t.Errorf("page.opened does not carry %s: %s", want, event.Payload)
			}
		}
	}
	if !said {
		t.Error("nothing was written to the record about the page that was opened")
	}
}

func TestAPageThatIsNotTextSaysSoInOneLine(t *testing.T) {
	set, _ := setup(t)
	server := site(t)
	for _, want := range []struct {
		path string
		kind string
		says []string

		text bool
	}{
		{path: "/login", kind: PageSignin, text: true,
			says: []string{"asks for a password"}},
		{path: "/app", kind: PageScript, text: true,
			says: []string{"carries almost no text", "it draws itself with scripts"}},
		{path: "/no", kind: PageBlocked,
			says: []string{"HTTP 403 Forbidden"}},
		{path: "/gone", kind: PageError,
			says: []string{"HTTP 404 Not Found", "and no page"}},
	} {
		out := opened(t, set, server.URL+want.path)
		if lines := strings.Count(strings.TrimSpace(out), "\n"); lines != 0 {
			t.Errorf("%s answered in %d lines:\n%s", want.path, lines+1, out)
		}
		for _, said := range want.says {
			if !strings.Contains(out, said) {
				t.Errorf("%s does not say %q: %s", want.path, said, out)
			}
		}

		for _, never := range []string{"This page needs a browser", "The vendor's own page"} {
			if strings.Contains(out, never) {
				t.Errorf("%s tells the worker what to do (%q): %s", want.path, never, out)
			}
		}
		page := OpenPage(context.Background(), nil, server.URL+want.path)
		if page.Kind != want.kind {
			t.Errorf("%s came back as %q, not %q", want.path, page.Kind, want.kind)
		}
		switch {
		case want.text && page.Text == "":
			t.Errorf("%s threw away the text it had fetched", want.path)
		case want.text && !strings.Contains(out, `"artifact"`):
			t.Errorf("%s stored no artifact for the text it read: %s", want.path, out)
		case want.text && !strings.Contains(out, `"status":"ok"`):
			t.Errorf("%s answered as a refusal though it has text: %s", want.path, out)
		case !want.text && page.Text != "":
			t.Errorf("%s stored text for a page that is not one: %q", want.path, page.Text)
		case !want.text && !strings.Contains(out, `"reason":`):
			t.Errorf("%s answered with no reason: %s", want.path, out)
		}
	}
}

func TestAPageThatDoesNotAnswerSaysSo(t *testing.T) {
	set, _ := setup(t)
	set.HTTP = &http.Client{Timeout: 50 * time.Millisecond}
	server := site(t)
	out := opened(t, set, server.URL+"/slow")
	if !strings.Contains(out, "did not answer within") {
		t.Errorf("a page that never answered says:\n%s", out)
	}
}

func TestTextIsHandedOverAsItIs(t *testing.T) {
	set, _ := setup(t)
	server := site(t)
	out := openedResult(t, set, server.URL+"/notes.txt")
	if out.Kind != "text" || out.Text != "the whole of the note, as it stands" {
		t.Errorf("a text page was not handed over as it is:\n%+v", out)
	}
}

func TestARedirectChainRecordsWhereItEnded(t *testing.T) {
	set, _ := setup(t)
	server := site(t)
	page := OpenPage(context.Background(), nil, server.URL+"/moved")
	if page.FinalURL != server.URL+"/hours" {
		t.Errorf("the chain ended at %q", page.FinalURL)
	}
	out := openedResult(t, set, server.URL+"/moved")
	if out.URL != server.URL+"/hours" || out.Asked != server.URL+"/moved" {
		t.Errorf("the answer does not say where the page was asked for and found:\n%+v", out)
	}
}

func TestTheSizeCapIsSaidRatherThanApplied(t *testing.T) {
	set, _ := setup(t)
	server := site(t)
	page := OpenPage(context.Background(), nil, server.URL+"/long")
	if !page.Capped {
		t.Fatal("a page over the cap was not marked as capped")
	}
	if len(page.Text) > OpenMaxBytes {
		t.Errorf("more than the cap was kept: %d characters", len(page.Text))
	}
	out := openedResult(t, set, server.URL+"/long")
	if !out.Capped {
		t.Errorf("the cap was applied without being said:\n%+v", out)
	}
	if out.Status != schema.StatusCut || out.Shown != OpenHeadChars || out.Chars <= out.Shown {
		t.Errorf("the answer does not say how much of the page is in it:\n%+v", out)
	}
}

func TestOnlyThePublicWebIsOpened(t *testing.T) {
	set, _ := setup(t)
	for _, address := range []string{"file:///etc/passwd", "not a url at all", ""} {
		out := openedResult(t, set, address)
		if out.Status == schema.StatusOK || out.Artifact != "" {
			t.Errorf("%q was opened as a page:\n%+v", address, out)
		}
	}

	page := OpenPage(context.Background(), &http.Client{Timeout: time.Millisecond},
		"https://user:secret@example.invalid/x")
	if strings.Contains(page.URL, "secret") || strings.Contains(page.Line, "secret") {
		t.Errorf("a password in the address survived: %+v", page)
	}
}

func TestOpenDoesNotReachThisMachineOrItsNetwork(t *testing.T) {
	server := site(t)
	t.Setenv(EnvOpenPrivate, "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")
	for _, address := range []string{server.URL + "/notes.txt", "http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/", "http://[::1]/"} {
		page := OpenPage(context.Background(), nil, address)
		if page.Kind != PageError || !strings.Contains(page.Line, "not a public address") {
			t.Errorf("open of %s gave kind %q: %s", address, page.Kind, page.Line)
		}
	}
}
