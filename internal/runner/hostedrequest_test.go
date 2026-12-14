package runner

import (
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func asked(t *testing.T, s *scripted) []model.ModelInput {
	t.Helper()
	provider, err := s.runner.Models.Get(model.ProviderMock)
	if err != nil {
		t.Fatal(err)
	}
	mock, ok := provider.(*model.MockProvider)
	if !ok {
		t.Fatalf("the registry built a %T, not the mock", provider)
	}
	return mock.Asked()
}

func carriesFunction(input model.ModelInput, name string) bool {
	for _, def := range input.Tools {
		if def.Name == name {
			return true
		}
	}
	return false
}

func TestAHostedSeatWithNoIndexAsksForTheHostedSearchAndHoldsNoWebFunction(t *testing.T) {
	t.Setenv(tools.EnvBraveKey, "")
	s := hostedStep(t)
	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}

	requests := asked(t, s)
	if len(requests) == 0 {
		t.Fatal("the step made no request at all")
	}
	for i, input := range requests {
		if !input.WebSearch {
			t.Errorf("turn %d asked for no web search", i)
		}
		if carriesFunction(input, schema.Web) {
			t.Errorf("turn %d holds the `web` function beside the hosted search", i)
		}
	}
}

func TestAnIndexTurnsTheHostedSearchOffAndHoldsTheWebFunction(t *testing.T) {
	s := hostedStep(t)
	s.runner.Web = stubSearch("one result")
	if status, _ := s.runStep(t, s.step, false); status != store.StepDone {
		t.Fatalf("the step landed %s", status)
	}

	requests := asked(t, s)
	if len(requests) == 0 {
		t.Fatal("the step made no request at all")
	}
	for i, input := range requests {
		if input.WebSearch {
			t.Errorf("turn %d asked for the hosted search beside the index", i)
		}
		if !carriesFunction(input, schema.Web) {
			t.Errorf("turn %d does not hold the `web` function", i)
		}
	}
}
