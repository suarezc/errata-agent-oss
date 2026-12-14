package server

import (
	"net/http"
	"testing"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

type logPage struct {
	Latest int64         `json:"latest"`
	Events []store.Event `json:"events"`
}

func TestTheLogIsReadFromAWatermarkAndNarrowedByType(t *testing.T) {
	c := newClient(t)
	wrote := func(eventType, text string) {
		t.Helper()
		if err := c.store.Append(eventType, store.EventIDs{},
			map[string]any{"text": text}); err != nil {
			t.Fatal(err)
		}
	}
	wrote(notify.EventOutbound, "Looking that up.")

	var head logPage
	c.do(http.MethodGet, "/events?limit=1", nil, http.StatusOK, &head)
	if head.Latest != 1 {
		t.Fatalf("latest = %d: %+v", head.Latest, head.Events)
	}

	wrote(notify.EventInbound, "and the one before it?")
	wrote(notify.EventOutbound, "Kiku’s House Kyoto, $39 a night.")

	var after logPage
	c.do(http.MethodGet, "/events?type="+notify.EventOutbound+"&since=1",
		nil, http.StatusOK, &after)
	if len(after.Events) != 1 || after.Latest != 3 {
		t.Fatalf("events = %+v, latest = %d", after.Events, after.Latest)
	}
	if payload := string(after.Events[0].Payload); payload == "" ||
		after.Events[0].Type != notify.EventOutbound {
		t.Errorf("event = %+v", after.Events[0])
	}

	var byTime logPage
	c.do(http.MethodGet, "/events?since=2020-01-01T00:00:00Z", nil, http.StatusOK, &byTime)
	if len(byTime.Events) != 3 {
		t.Errorf("events since an instant = %d", len(byTime.Events))
	}
	c.do(http.MethodGet, "/events?since=yesterday", nil, http.StatusBadRequest, nil)

	rec := record(c.server, authless(http.MethodGet, "/events"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated GET /events = %d", rec.Code)
	}
}
