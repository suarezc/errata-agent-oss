package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func limitTo(c *Core, domains ...string) {
	c.profile.WebDomains = func() []string { return domains }
}

func TestUnderADomainListTheAgentAndItsWorkersSearchOnlyThoseDomains(t *testing.T) {
	c := workerRun(t)
	hosting(c, true)
	limitTo(c, "acme.example")
	runWorker(t, c)

	agent, worker := seatRequests(t, c)
	for _, input := range append(agent, worker...) {
		if !input.WebSearch || strings.Join(input.WebDomains, ",") != "acme.example" {
			t.Errorf("a request searched %v with domains %v, want acme.example alone",
				input.WebSearch, input.WebDomains)
		}
	}
}

func TestTheVerdictSearchesOnlyTheDomainList(t *testing.T) {
	base := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	c, _, _ := timed(t, base, model.MockRule{When: verdictMarker, Times: 1,
		Call: verdictCall(store.VerdictFalse, false, "the room is $240")})
	hosting(c, true)
	limitTo(c, "acme.example")
	wake, err := c.Store.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: base.Add(time.Minute), Every: "2m", Prompt: "Tell him.",
		Trigger: "the price is under $200", Watch: "the room price", Stop: "never"})
	if err != nil {
		t.Fatal(err)
	}
	c.judge(context.Background(), wake, base.Add(time.Minute))
	asked := mockOf(t, c).Asked()
	if len(asked) == 0 {
		t.Fatal("the verdict asked the model nothing")
	}
	for _, input := range asked {
		if !input.WebSearch || strings.Join(input.WebDomains, ",") != "acme.example" {
			t.Errorf("a verdict request searched %v with domains %v", input.WebSearch, input.WebDomains)
		}
	}
}

func TestAHostedSearchThatTakesNoDomainListIsOffUnderAListAndTheStartSaysWhy(t *testing.T) {
	c := workerRun(t)
	c.Models.MockNoDomainFilter = true
	hosting(c, true)
	limitTo(c, "acme.example")
	runWorker(t, c)

	agent, worker := seatRequests(t, c)
	for _, input := range append(agent, worker...) {
		if input.WebSearch {
			t.Errorf("a request searched the web with domains %v, want no search", input.WebDomains)
		}
	}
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
	for _, seat := range []string{"agent", "worker", "verdict"} {
		if seats[seat]["search"] != tools.SearchNone || !strings.Contains(seats[seat]["off"], "no domain list") {
			t.Errorf("the start event says the %s's search is %v", seat, seats[seat])
		}
	}
}
