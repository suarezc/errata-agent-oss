package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const brave402 = `{"type":"ErrorResponse","error":{"status":402,` +
	`"detail":"Prepaid credit balance is insufficient for this request. Top up to continue."}}`

// stubIndex answers status with body until status is set to 200, then ok.
type stubIndex struct {
	status atomic.Int32
	body   atomic.Value
	asked  atomic.Int32
	srv    *httptest.Server
}

func newStubIndex(t *testing.T, status int, body, ok string) *stubIndex {
	t.Helper()
	stub := &stubIndex{}
	stub.body.Store(body)
	stub.status.Store(int32(status))
	stub.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.asked.Add(1)
		if code := int(stub.status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(stub.body.Load().(string)))
			return
		}
		_, _ = w.Write([]byte(ok))
	}))
	t.Cleanup(stub.srv.Close)
	return stub
}

func webSet(t *testing.T, index *stubIndex) *Set {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	set := &Set{Store: db, TaskID: "t1", StepID: "s1",
		Web: BraveWeb{Key: "k", Endpoint: index.srv.URL, HTTP: index.srv.Client()}}
	return set
}

func searchWeb(t *testing.T, set *Set) (schema.WebSearchResult, string) {
	t.Helper()
	said, err := set.Run(context.Background(), schema.Web, "kyoto ryokan")
	if err != nil {
		t.Fatal(err)
	}
	var out schema.WebSearchResult
	if err := json.Unmarshal([]byte(said), &out); err != nil {
		t.Fatalf("the web result %q is not JSON: %v", said, err)
	}
	return out, said
}

func eventsOf(t *testing.T, db *store.Store, eventType string) []store.Event {
	t.Helper()
	events, err := db.EventsOfType(eventType, 100)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAnIndexOutageIsRecordedOnceAndItsEndOnce(t *testing.T) {
	index := newStubIndex(t, http.StatusPaymentRequired, brave402, braveFixture)
	set := webSet(t, index)

	for range 2 {
		out, said := searchWeb(t, set)
		if out.Status != schema.StatusError || out.Reason != schema.ReasonProviderError ||
			!strings.Contains(out.Detail, "Brave answered 402") {
			t.Fatalf("with Brave at 402 the result is %s", said)
		}
	}
	down := eventsOf(t, set.Store, EventWebDown)
	if len(down) != 1 {
		t.Fatalf("two searches in one outage wrote %d web.down, want 1", len(down))
	}
	var mark indexMark
	_ = json.Unmarshal(down[0].Payload, &mark)
	if mark.Index != "brave" || mark.Status != 402 || !strings.Contains(mark.Text, "Prepaid credit") {
		t.Errorf("web.down holds %s", down[0].Payload)
	}
	state := ReadIndexState(set.Store, "brave")
	if state.State != IndexDown || state.Status != 402 || state.Since != down[0].At {
		t.Errorf("the state mid-outage is %+v", state)
	}

	index.status.Store(http.StatusOK)
	for range 2 {
		out, said := searchWeb(t, set)
		if out.Status != schema.StatusOK || len(out.Results) == 0 {
			t.Fatalf("with Brave back the result is %s, want ok", said)
		}
	}
	up := eventsOf(t, set.Store, EventWebUp)
	if len(up) != 1 {
		t.Fatalf("Brave's return wrote %d web.up, want 1", len(up))
	}
	if state := ReadIndexState(set.Store, "brave"); state.State != IndexUp || state.Since != up[0].At {
		t.Errorf("the state after the outage is %+v", state)
	}
}

func TestAnIndexThatAnswersWritesNoOutage(t *testing.T) {
	set := webSet(t, newStubIndex(t, http.StatusOK, "", braveFixture))
	if out, said := searchWeb(t, set); out.Status != schema.StatusOK {
		t.Fatalf("the result is %s, want ok", said)
	}
	for _, eventType := range []string{EventWebDown, EventWebUp} {
		if got := len(eventsOf(t, set.Store, eventType)); got != 0 {
			t.Errorf("a search Brave answered wrote %d %s", got, eventType)
		}
	}
}

func TestARateLimitIsNotAnOutageAndAQuotaIs(t *testing.T) {
	index := newStubIndex(t, http.StatusTooManyRequests,
		`{"error":{"code":"RATE_LIMITED","detail":"Request rate limit exceeded for plan."}}`, braveFixture)
	set := webSet(t, index)

	searchWeb(t, set)
	if got := len(eventsOf(t, set.Store, EventWebDown)); got != 0 {
		t.Errorf("a per-second 429 wrote %d web.down", got)
	}
	index.body.Store(`{"error":{"code":"QUOTA_LIMITED","detail":"Request quota limit exceeded for plan."}}`)
	searchWeb(t, set)
	if got := len(eventsOf(t, set.Store, EventWebDown)); got != 1 {
		t.Errorf("a quota 429 wrote %d web.down, want 1", got)
	}
}
