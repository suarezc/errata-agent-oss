package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"errata-agent/internal/google"
	"errata-agent/internal/prompts/schema"
)

func fakeWriter(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *google.Calendar {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &google.Calendar{Client: &google.Client{
		Identity:   google.Owner,
		Credential: google.Credential{RefreshToken: "refresh-value", Account: "owner@example.com"},
		OAuth:      google.OAuthClient{ID: "test-client"},
		TokenURL:   server.URL + "/token", APIBase: server.URL, HTTP: server.Client(),
	}}
}

func addEvent(t *testing.T, writer *google.Calendar, args string) schema.CalendarAddResult {
	t.Helper()
	var out schema.CalendarAddResult
	raw := CalendarAddCall(context.Background(), writer, "America/New_York", json.RawMessage(args))
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func savingWriter(t *testing.T, sent *map[string]any, path *string) *google.Calendar {
	return fakeWriter(t, func(w http.ResponseWriter, r *http.Request) {
		*path = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, sent)
		summary, _ := (*sent)["summary"].(string)
		location, _ := (*sent)["location"].(string)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "e-1", "summary": summary,
			"location": location, "htmlLink": "https://calendar.google.com/event?eid=e-1"})
	})
}

func TestATimeWithoutAnOffsetIsTheOwnersAndLastsAnHour(t *testing.T) {
	var sent map[string]any
	var path string
	out := addEvent(t, savingWriter(t, &sent, &path),
		`{"title":"Dentist","start":"2026-10-12T15:00","end":null,`+
			`"location":"12 Main St","notes":"Bring the insurance card."}`)
	if out.Status != schema.StatusOK || out.Title != "Dentist" ||
		out.When != "Mon Oct 12 2026, 3:00 PM EDT – 4:00 PM EDT" ||
		out.Location != "12 Main St" || out.Calendar != "owner@example.com" ||
		out.Link != "https://calendar.google.com/event?eid=e-1" {
		t.Errorf("answer = %+v", out)
	}
	if path != "/calendar/v3/calendars/primary/events" {
		t.Errorf("path = %s", path)
	}
	start, _ := sent["start"].(map[string]any)
	end, _ := sent["end"].(map[string]any)
	if start["dateTime"] != "2026-10-12T15:00:00-04:00" || start["timeZone"] != "America/New_York" ||
		end["dateTime"] != "2026-10-12T16:00:00-04:00" || start["date"] != nil {
		t.Errorf("start = %+v, end = %+v", start, end)
	}
	if sent["description"] != "Bring the insurance card." {
		t.Errorf("body = %+v", sent)
	}
}

func TestAFullTimeKeepsItsInstant(t *testing.T) {
	var sent map[string]any
	var path string
	out := addEvent(t, savingWriter(t, &sent, &path),
		`{"title":"Call","start":"2026-10-12T12:00:00-07:00","end":"2026-10-12T12:30:00-07:00"}`)
	if out.When != "Mon Oct 12 2026, 3:00 PM EDT – 3:30 PM EDT" {
		t.Errorf("when = %q", out.When)
	}
	start, _ := sent["start"].(map[string]any)
	if start["dateTime"] != "2026-10-12T15:00:00-04:00" {
		t.Errorf("start = %+v", start)
	}
}

func TestADateIsAllDayAndItsEndIsTheLastDay(t *testing.T) {
	var sent map[string]any
	var path string
	out := addEvent(t, savingWriter(t, &sent, &path),
		`{"title":"Lisbon","start":"2026-10-12","end":"2026-10-14"}`)
	if out.Status != schema.StatusOK ||
		out.When != "all day, Mon Oct 12 2026 to Wed Oct 14 2026" {
		t.Errorf("answer = %+v", out)
	}
	start, _ := sent["start"].(map[string]any)
	end, _ := sent["end"].(map[string]any)
	if start["date"] != "2026-10-12" || end["date"] != "2026-10-15" ||
		start["dateTime"] != nil || start["timeZone"] != nil {
		t.Errorf("start = %+v, end = %+v — Google's all-day end is the day after", start, end)
	}

	out = addEvent(t, savingWriter(t, &sent, &path), `{"title":"Holiday","start":"2026-10-12"}`)
	end, _ = sent["end"].(map[string]any)
	if out.When != "all day, Mon Oct 12 2026" || end["date"] != "2026-10-13" {
		t.Errorf("when = %q, end = %+v", out.When, end)
	}
}

func TestACallThatDoesNotReadIsRefusedAndNothingIsSent(t *testing.T) {
	writer := fakeWriter(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("%s was sent", r.URL.Path)
	})
	for _, args := range []string{
		`{"title":"","start":"2026-10-12T15:00"}`,
		`{"title":"x","start":"next tuesday"}`,
		`{"title":"x","start":"2026-10-12","end":"2026-10-12T17:00"}`,
		`{"title":"x","start":"2026-10-12T15:00","end":"2026-10-12T14:00"}`,
		`{"title":"x","start":"2026-10-14","end":"2026-10-12"}`,
		`{"title":`,
	} {
		out := addEvent(t, writer, args)
		if out.Status != schema.StatusRefused || out.Reason != schema.ReasonBadArguments ||
			out.Detail == "" {
			t.Errorf("%s: %+v", args, out)
		}
	}
}

func TestWithNoOwnerSignInTheCallIsRefused(t *testing.T) {
	out := addEvent(t, nil, `{"title":"x","start":"2026-10-12T15:00"}`)
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNotOnThisServer {
		t.Errorf("answer = %+v", out)
	}
}

func TestWhatGoogleRefusesIsAProviderErrorWithItsText(t *testing.T) {
	writer := fakeWriter(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"Insufficient Permission"}}`))
	})
	out := addEvent(t, writer, `{"title":"x","start":"2026-10-12T15:00"}`)
	if out.Status != schema.StatusError || out.Reason != schema.ReasonProviderError ||
		!strings.Contains(out.Detail, "Insufficient Permission") {
		t.Errorf("answer = %+v", out)
	}
}

func TestOnlyTheOwnersSeatIsOfferedTheAddAndOnlyWithASignInThatWrites(t *testing.T) {
	has := func(seat schema.Seat, offer schema.Offer) bool {
		for _, name := range schema.Names(schema.Offered(seat, offer)) {
			if name == schema.CalendarAdd {
				return true
			}
		}
		return false
	}
	if !has(schema.Agent, schema.Offer{CalendarAdd: true}) {
		t.Error("the owner's seat with a writing sign-in is not offered the add")
	}
	if has(schema.Agent, schema.Offer{Calendar: true}) {
		t.Error("a sign-in that only reads is offered the add")
	}
	if has(schema.Worker, schema.Offer{Calendar: true, CalendarAdd: true}) {
		t.Error("a worker is offered the add")
	}
}
