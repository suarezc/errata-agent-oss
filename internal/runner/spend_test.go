package runner

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func TestACallFilesItsTokensOnTheEventItCompletes(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{{Reply: "they close at six."}}

	caller := &Caller{Store: db, Models: models}
	if _, err := caller.Call(t.Context(), model.SeatAgent, store.EventIDs{},
		"you are the agent", "when do they close?"); err != nil {
		t.Fatal(err)
	}

	events, err := db.EventsOfType(EventRequestCompleted, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	var payload struct {
		Role         string `json:"role"`
		InputTokens  *int   `json:"inputTokens"`
		CachedTokens *int   `json:"cachedTokens"`
		OutputTokens *int   `json:"outputTokens"`
	}
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Role != string(model.SeatAgent) {
		t.Errorf("role = %q", payload.Role)
	}
	if payload.InputTokens == nil || payload.CachedTokens == nil || payload.OutputTokens == nil {
		t.Fatalf("the event carries no token counts: %s", events[0].Payload)
	}
	if *payload.InputTokens <= 0 || *payload.OutputTokens <= 0 {
		t.Errorf("tokens = %d in, %d out", *payload.InputTokens, *payload.OutputTokens)
	}
	if *payload.CachedTokens != 0 {
		t.Errorf("cached = %d, want 0 from the mock", *payload.CachedTokens)
	}
}
