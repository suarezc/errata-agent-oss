package core

import (
	"context"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/tools"
)

type fixedIndex string

func (fixedIndex) Name() string { return "fixed" }

func (f fixedIndex) Search(context.Context, string) (string, error) { return string(f), nil }

func TestStatusNamesTheAgentSeatsOneSearch(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	t.Setenv(tools.EnvBraveKey, "")
	models := model.NewRegistry(nil)
	c := &Core{Models: models}
	if got := c.WebName(); got != tools.SearchNone {
		t.Errorf("WebName = %q, want none", got)
	}
	models.MockHostedSearch = true
	models.Invalidate(model.ProviderMock)
	if got := c.WebName(); got != tools.SearchProvider {
		t.Errorf("WebName = %q, want provider", got)
	}
	t.Setenv(tools.EnvBraveKey, "sk-test-not-a-real-token")
	if got := c.WebName(); got != "brave" {
		t.Errorf("WebName = %q, want the index's name", got)
	}
}
