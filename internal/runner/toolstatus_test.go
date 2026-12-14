package runner

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestToolCalledRecordsARefusal(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	caller := &Caller{Store: db}

	refused := schema.Answer(map[string]string{
		"status": schema.StatusRefused, "reason": schema.ReasonNotOnThisServer,
		"detail": "no Google sign-in"})
	caller.Tool(store.EventIDs{}, "calendar_events", `{}`, refused, 0)
	caller.Tool(store.EventIDs{}, "search", `{}`, `{"status":"ok","results":[]}`, 0)
	caller.Tool(store.EventIDs{}, "read", `{}`, "plain text", 0)

	events, err := db.EventsOfType(EventToolCalled, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]any{}
	for _, event := range events {
		payload := map[string]any{}
		_ = json.Unmarshal(event.Payload, &payload)
		got[payload["tool"].(string)] = payload
	}
	if got["calendar_events"]["status"] != schema.StatusRefused ||
		got["calendar_events"]["reason"] != schema.ReasonNotOnThisServer {
		t.Fatalf("refused call = %v, want its status and reason", got["calendar_events"])
	}
	for _, tool := range []string{"search", "read"} {
		if _, found := got[tool]["status"]; found {
			t.Fatalf("%s = %v, want no status on a call that was not refused", tool, got[tool])
		}
	}
}
