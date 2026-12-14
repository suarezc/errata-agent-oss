package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/tools"
)

func TestStatusSaysWhichWebSearchTheServerHas(t *testing.T) {
	t.Setenv(tools.EnvBraveKey, "")
	c := newClient(t)
	if got := webSearchName(t, c.server); got != tools.SearchNone {
		t.Errorf("/status says the search is %q, want none", got)
	}
	t.Setenv(tools.EnvBraveKey, "sk-test-not-a-real-token")
	if got := webSearchName(t, c.server); got != "brave" {
		t.Errorf("/status says the search is %q, want brave", got)
	}
}

func webSearchName(t *testing.T, srv *Server) string {
	t.Helper()
	block, ok := statusOf(t, srv)["web"].(map[string]any)
	if !ok {
		t.Fatal("/status says nothing about the web search")
	}
	name, _ := block["search"].(string)
	return name
}

func TestStatusSaysWhenTheIndexWentDownAndCameBack(t *testing.T) {
	t.Setenv(tools.EnvBraveKey, "sk-test-not-a-real-token")
	c := newClient(t)
	status := atomic.Int32{}
	status.Store(http.StatusPaymentRequired)
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":{"detail":"Prepaid credit balance is insufficient."}}`))
			return
		}
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"A","url":"https://a.example/","description":"a"}]}}`))
	}))
	defer brave.Close()
	set := &tools.Set{Store: c.store,
		Web: tools.BraveWeb{Key: "k", Endpoint: brave.URL, HTTP: brave.Client()}}

	if got := indexState(t, c.server); got["state"] != tools.IndexUp || got["since"] != nil {
		t.Errorf("before any outage /status says %v", got)
	}
	if _, err := set.Run(context.Background(), schema.Web, "a"); err != nil {
		t.Fatal(err)
	}
	down := indexState(t, c.server)
	if down["state"] != tools.IndexDown || down["status"] != float64(402) ||
		down["since"] == nil || !strings.Contains(down["text"].(string), "Prepaid credit") {
		t.Errorf("mid-outage /status says %v", down)
	}
	status.Store(http.StatusOK)
	if _, err := set.Run(context.Background(), schema.Web, "a"); err != nil {
		t.Fatal(err)
	}
	came, err := c.store.EventsOfType(tools.EventWebUp, 1)
	if err != nil || len(came) != 1 {
		t.Fatalf("the index's return wrote %v, %v", came, err)
	}
	if up := indexState(t, c.server); up["state"] != tools.IndexUp || up["since"] != came[0].At {
		t.Errorf("after the outage /status says %v, want up since %s", up, came[0].At)
	}
}

func indexState(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	web, _ := statusOf(t, srv)["web"].(map[string]any)
	state, ok := web["index"].(map[string]any)
	if !ok {
		t.Fatalf("/status says nothing about the index: %v", web)
	}
	return state
}
