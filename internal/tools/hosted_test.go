package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

func workerRequest(t *testing.T, defs []model.ToolDef, hosted bool) struct {
	Tools []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"tools"`
} {
	t.Helper()
	var body struct {
		Tools []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tools"`
	}
	raw, err := json.Marshal(model.BuildCodexOAuthRequest(
		model.ModelInput{System: "s", User: "go", Tools: defs, WebSearch: hosted},
		"gpt-5.6-luna"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestEachSeatHasExactlyOneWebSearch(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	models := model.NewRegistry(nil)
	models.MockHostedSearch = true

	got := SeatSearch(echoSearcher{}, models, model.SeatWorker)
	if got.Kind != SearchIndex || !got.Offers() || got.Hosted() || WebName(got) != "echo" {
		t.Errorf("an index and a hosted search gave %+v, want the index alone", got)
	}
	got = SeatSearch(nil, models, model.SeatWorker)
	if got.Kind != SearchProvider || got.Offers() || !got.Hosted() {
		t.Errorf("no index and a hosted search gave %+v, want the provider's", got)
	}
	if _, off := got.Searcher().(Offline); !off {
		t.Errorf("a seat with no index calls %T from `web`", got.Searcher())
	}
	models.MockHostedSearch = false
	models.Invalidate(model.ProviderMock)
	got = SeatSearch(Offline{}, models, model.SeatAgent)
	if got.Kind != SearchNone || got.Offers() || got.Hosted() || WebName(got) != SearchNone {
		t.Errorf("neither gave %+v, want none", got)
	}
}

type echoSearcher struct{}

func (echoSearcher) Name() string { return "echo" }

func (echoSearcher) Search(_ context.Context, query string) (string, error) {
	return "searched: " + query, nil
}

func TestAWorkerWithoutOneKeepsTheWebFunctionAndAsksForNoHostedTool(t *testing.T) {
	body := workerRequest(t, schema.Seated(schema.Agent), false)
	hosted, function := 0, 0
	for _, tool := range body.Tools {
		if tool.Type == model.DefaultCodexWebSearchTool {
			hosted++
		}
		if tool.Name == schema.Web {
			function++
		}
	}
	if hosted != 0 || function != 1 {
		t.Errorf("tools = %+v, want the web function and no hosted search", body.Tools)
	}
}

func TestTheRefusalListsTheSeatsWholeTable(t *testing.T) {
	for _, set := range []*Set{{Seat: schema.Agent}, {Seat: schema.Agent, Hosted: true}} {
		out, err := set.Run(t.Context(), "nonesuch", "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, schema.Web) {
			t.Errorf("hosted=%v is not told it holds the web function: %s", set.Hosted, out)
		}
		if !strings.Contains(out, schema.TellTool) {
			t.Errorf("hosted=%v was told a shorter list than it holds: %s", set.Hosted, out)
		}
	}
}
