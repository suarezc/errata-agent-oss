package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

type excerptIndex struct{}

func (excerptIndex) Name() string { return "excerpts" }

func (excerptIndex) Search(_ context.Context, query string) (string, error) {
	rows, err := json.Marshal(tools.WebAnswer{Query: query, Results: []tools.WebResult{{
		URL: "https://piece.example/kyoto", Site: "piece.example", Title: "Paper Hostel Kyoto",
		Excerpt: "Paper Hostel Kyoto, from ¥4,200 a bed",
	}}})
	return string(rows), err
}

func workerRun(t *testing.T) *Core {
	t.Helper()
	t.Setenv(tools.EnvBraveKey, "")
	return loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Paper Hostel it is."},
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},
		model.MockRule{When: "<brief>\nFind a hostel", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"Kyoto hostel"}`)},
		model.MockRule{When: "<call_output>", Times: 1, Reply: "Paper Hostel Kyoto, a bed from ¥4,200."},
	)
}

func runWorker(t *testing.T, c *Core) {
	t.Helper()
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	waitForWorker(t, c, span.ID)
	c.Wait()
}

func hosting(c *Core, on bool) {
	c.Models.MockHostedSearch = on
	c.Models.Invalidate(model.ProviderMock)
}

// seatRequests splits the agent's requests from a worker's by a tool only one seat holds.
func seatRequests(t *testing.T, c *Core) (agent, worker []model.ModelInput) {
	t.Helper()
	for _, input := range mockOf(t, c).Asked() {
		switch {
		case offers(input, schema.SpawnTool):
			agent = append(agent, input)
		case offers(input, schema.BrowserOpenTool):
			worker = append(worker, input)
		}
	}
	if len(agent) == 0 || len(worker) == 0 {
		t.Fatalf("agent requests %d, worker requests %d: want both seats", len(agent), len(worker))
	}
	return agent, worker
}

func offers(input model.ModelInput, name string) bool {
	for _, def := range input.Tools {
		if def.Name == name {
			return true
		}
	}
	return false
}

func TestWithAnIndexBothSeatsHoldWebAndNoHostedSearch(t *testing.T) {
	c := workerRun(t)
	hosting(c, true)
	c.Runner.Web = excerptIndex{}
	runWorker(t, c)

	agent, worker := seatRequests(t, c)
	for _, input := range append(agent, worker...) {
		if !offers(input, schema.Web) || input.WebSearch {
			t.Errorf("a request holds web=%v and hosted=%v, want the index alone",
				offers(input, schema.Web), input.WebSearch)
		}
	}
	answered := false
	for _, input := range worker {
		for _, item := range input.Items {
			if item.CallOutput != nil && strings.Contains(item.CallOutput.Output, `"excerpt":"Paper Hostel Kyoto`) {
				answered = true
			}
		}
	}
	if !answered {
		t.Error("the worker was not handed the index's results with their excerpt")
	}
}

func TestWithNoIndexAHostedSeatHoldsNoWebTool(t *testing.T) {
	c := workerRun(t)
	hosting(c, true)
	runWorker(t, c)

	agent, worker := seatRequests(t, c)
	for _, input := range append(agent, worker...) {
		if offers(input, schema.Web) || !input.WebSearch {
			t.Errorf("a request holds web=%v and hosted=%v, want the provider's search alone",
				offers(input, schema.Web), input.WebSearch)
		}
	}
}

func TestWithNeitherASeatHasNoWebSearchAndTheStartSaysNone(t *testing.T) {
	c := workerRun(t)
	runWorker(t, c)

	agent, worker := seatRequests(t, c)
	for _, input := range append(agent, worker...) {
		if offers(input, schema.Web) || input.WebSearch {
			t.Errorf("a request holds web=%v and hosted=%v, want no search",
				offers(input, schema.Web), input.WebSearch)
		}
	}

	if err := c.RecordSearch(); err != nil {
		t.Fatal(err)
	}
	events, err := c.Store.EventsOfType(EventWebSearch, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("%s events = %d, want 1", EventWebSearch, len(events))
	}
	var seats map[string]map[string]string
	if err := json.Unmarshal(events[0].Payload, &seats); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []string{"agent", "worker"} {
		if seats[seat]["search"] != tools.SearchNone {
			t.Errorf("the start event says the %s's search is %v, want none", seat, seats[seat])
		}
	}
}

func TestTheStartEventNamesTheIndex(t *testing.T) {
	c := workerRun(t)
	hosting(c, true)
	c.Runner.Web = excerptIndex{}
	if err := c.RecordSearch(); err != nil {
		t.Fatal(err)
	}
	events, err := c.Store.EventsOfType(EventWebSearch, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %v, %v", events, err)
	}
	var seats map[string]map[string]string
	if err := json.Unmarshal(events[0].Payload, &seats); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []string{"agent", "worker"} {
		if seats[seat]["search"] != tools.SearchIndex || seats[seat]["index"] != "excerpts" {
			t.Errorf("the start event says the %s's search is %v, want the index", seat, seats[seat])
		}
	}
}

// signingIn saves a Google sign-in when the agent's first lookup runs.
type signingIn struct{ db *store.Store }

func (signingIn) Name() string { return "signing-in" }

func (s signingIn) Search(context.Context, string) (string, error) {
	_, err := google.Save(s.db, google.Owner, google.Credential{RefreshToken: "r",
		Account: "c@example.com",
		Scopes:  []string{google.ScopeCalendarReadonly, google.ScopeGmailReadonly}})
	return `{"query":"q","results":[]}`, err
}

func TestAGoogleSignInOffersItsToolsOnTheNextRequest(t *testing.T) {
	client := filepath.Join(t.TempDir(), google.DefaultClientFile)
	if err := os.WriteFile(client, []byte(`{"web":{"client_id":"c","client_secret":"s",`+
		`"auth_uri":"https://accounts.google.com/o/oauth2/auth",`+
		`"token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`),
		0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(google.ClientFileEnv, client)
	const ask = "what is on my calendar tomorrow"
	c := loop(t,
		model.MockRule{When: ask, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"calendar"}`)},
		model.MockRule{When: "<call_output>", Times: 1, Reply: "Nothing yet."},
	)
	c.Runner.Web = signingIn{db: c.Store}
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	var agent []model.ModelInput
	for _, input := range mockOf(t, c).Asked() {
		if offers(input, schema.SpawnTool) {
			agent = append(agent, input)
		}
	}
	if len(agent) < 2 {
		t.Fatalf("agent requests = %d, want the lookup and the reply", len(agent))
	}
	first, next := agent[0], agent[1]
	for _, name := range []string{schema.CalendarEvents, schema.MailSearch} {
		if offers(first, name) {
			t.Errorf("the request before any sign-in holds %s", name)
		}
		if !offers(next, name) {
			t.Errorf("the request after the sign-in does not hold %s", name)
		}
	}
}
