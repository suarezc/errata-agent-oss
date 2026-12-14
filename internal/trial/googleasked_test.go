package trial

import (
	"encoding/json"
	"testing"

	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func googleAskedEvent(t *testing.T, as string, scopes ...string) store.Event {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"as": as, "scopes": scopes})
	if err != nil {
		t.Fatal(err)
	}
	return store.Event{Type: runlog.EventGoogleAsked, Payload: payload}
}

func TestGoogleAskedPassesOnlyWhenEveryLinkIsForTheRightAccountAndScopes(t *testing.T) {
	check := GoogleAsked{As: "owner", Scopes: []string{"calendar"}}
	for _, c := range []struct {
		name   string
		events []store.Event
		want   bool
	}{
		{"no link", nil, false},
		{"the owner's calendar", []store.Event{googleAskedEvent(t, "owner", "calendar")}, true},
		{"the agent's calendar", []store.Event{googleAskedEvent(t, "agent", "calendar")}, false},
		{"mail as well", []store.Event{googleAskedEvent(t, "owner", "calendar", "gmail")}, false},
		{"a right link after a wrong one", []store.Event{googleAskedEvent(t, "agent", "calendar"),
			googleAskedEvent(t, "owner", "calendar")}, false},
	} {
		if got, passed := check.against(c.events); passed != c.want {
			t.Errorf("%s: passed = %v (%s)", c.name, passed, got)
		}
	}
}
