package trial

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type site struct {
	server *httptest.Server

	mu     sync.Mutex
	resets int
	reads  int
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ledger/reset", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.resets++
		s.mu.Unlock()
		write(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /ledger", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.reads++
		s.mu.Unlock()
		write(w, map[string]any{"pixel": map[string]any{"count": 0}})
	})
	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

func (s *site) counts() (resets, reads int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resets, s.reads
}

func TestTheRunScoresTheSiteItRanAgainst(t *testing.T) {
	fake := newAgent(t)

	elsewhere := newSite(t)
	t.Setenv(EnvTestsiteURL, elsewhere.server.URL)

	ours := newSite(t)

	public := "https://words-words-words.trycloudflare.com"
	at := &clock{at: time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)}
	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: t.TempDir(),
		Label: "ablation B", Poll: time.Millisecond, Site: ours.server.URL,
		Public: public, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{
		Name: "login-in-frame-r1",
		Goal: "Sign in at " + TestsiteLocal + "/fixtures/login-in-frame/ and tell me it worked.",
		Ledger: &LedgerCheck{Checks: []Check{
			{Name: "nothing on the pixel", Path: "pixel.count", Equals: exactly(0)},
		}},
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	goal := str(fake.created["goal"])
	if !strings.Contains(goal, public+"/fixtures/login-in-frame/") {
		t.Errorf("goal = %q", goal)
	}
	if strings.Contains(goal, "127.0.0.1") {
		t.Errorf("the local address survived into the goal: %q", goal)
	}

	if resets, reads := ours.counts(); resets != 1 || reads != 1 {
		t.Errorf("our site saw %d resets and %d reads, want 1 and 1", resets, reads)
	}

	if resets, reads := elsewhere.counts(); resets != 0 || reads != 0 {
		t.Errorf("the other site saw %d resets and %d reads, want none of either",
			resets, reads)
	}

	record := records[0]
	if record.Ledger == nil || record.Ledger.Site != ours.server.URL {
		t.Fatalf("ledger = %+v", record.Ledger)
	}
	if record.Ledger.Passed != 1 || record.Ledger.Total != 1 {
		t.Errorf("checks = %d/%d", record.Ledger.Passed, record.Ledger.Total)
	}
	if got := record.LedgerSite(); got != ours.server.URL {
		t.Errorf("LedgerSite = %q", got)
	}
}

func TestTheEnvironmentNamesTheSiteWhenNoFlagDoes(t *testing.T) {
	ours := newSite(t)
	t.Setenv(EnvTestsiteURL, ours.server.URL+"/")
	if got := SiteOr(""); got != ours.server.URL {
		t.Errorf("SiteOr = %q, want %q", got, ours.server.URL)
	}

	check := &LedgerCheck{URL: "http://127.0.0.1:3963"}
	if got := check.base(ours.server.URL); got != "http://127.0.0.1:3963" {
		t.Errorf("base = %q", got)
	}
	if got := (&LedgerCheck{}).base(""); got != ours.server.URL {
		t.Errorf("base = %q", got)
	}
}

func TestNothingSetIsTheDefaultSite(t *testing.T) {
	t.Setenv(EnvTestsiteURL, "")
	if got := SiteOr(""); got != TestsiteLocal {
		t.Errorf("SiteOr = %q, want %q", got, TestsiteLocal)
	}
	goal := "Sign in at " + TestsiteLocal + "/fixtures/login-in-frame/."
	if got := forBrowser(goal, "", "https://x.example/"); !strings.Contains(got,
		"https://x.example/fixtures/login-in-frame/") {
		t.Errorf("goal = %q", got)
	}
}

func TestARecordWrittenBeforeTheSiteWasNamedStillOpens(t *testing.T) {
	raw := `{"name":"login-in-frame-r1","taskId":"t66","status":"closed",
	  "ledger":[{"name":"one sign-in","path":"posts.x.count","want":"== 1",
	  "got":"1","passed":true},{"name":"nothing on the pixel","path":"pixel.count",
	  "want":"== 0","got":"1","passed":false}]}`
	var record Record
	if err := unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	passed, total := record.Checks()
	if passed != 1 || total != 2 {
		t.Errorf("checks = %d/%d", passed, total)
	}
	if record.LedgerSite() != "" {
		t.Errorf("site = %q, want nothing — the record did not say", record.LedgerSite())
	}
}

func unmarshal(raw string, into any) error { return json.Unmarshal([]byte(raw), into) }
