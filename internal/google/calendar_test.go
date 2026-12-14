package google

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const calendarListBody = `{"items":[
  {"id":"agent@errata.example","summary":"agent@errata.example","primary":true,"accessRole":"owner"},
  {"id":"alex@example.com","summary":"alex@example.com",
   "summaryOverride":"Alex","accessRole":"reader"},
  {"id":"gone@example.com","summary":"Gone","deleted":true}
]}`

const ownerEventsBody = `{"summary":"Alex","timeZone":"America/New_York","items":[
  {"id":"flight-1","summary":"Delta 2145 JFK to LAX",
   "description":"Confirmation code ABC123. Seat 14A. Terminal 4, gate B22.",
   "location":"John F. Kennedy International Airport",
   "htmlLink":"https://www.google.com/calendar/event?eid=flight1",
   "updated":"2026-08-30T11:00:00.000Z","status":"confirmed","eventType":"fromGmail",
   "source":{"url":"https://mail.google.com/mail/u/0/#all/abc","title":"Your Delta receipt"},
   "creator":{"email":"alex@example.com"},"organizer":{"email":"alex@example.com"},
   "start":{"dateTime":"2026-09-10T18:15:00-04:00"},
   "end":{"dateTime":"2026-09-10T21:40:00-07:00"}},
  {"id":"trip-1","summary":"Los Angeles","status":"confirmed","eventType":"default",
   "start":{"date":"2026-09-10"},"end":{"date":"2026-09-14"}},
  {"id":"gone-1","summary":"Cancelled thing","status":"cancelled",
   "start":{"dateTime":"2026-09-11T10:00:00-04:00"},
   "end":{"dateTime":"2026-09-11T11:00:00-04:00"}}
]}`

const agentEventsBody = `{"summary":"agent@errata.example","items":[
  {"id":"own-1","summary":"Weekly check","status":"confirmed",
   "start":{"dateTime":"2026-09-08T09:00:00-04:00"},
   "end":{"dateTime":"2026-09-08T09:30:00-04:00"}}
]}`

func fakeCalendar(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *Calendar {
	t.Helper()
	return fakeCalendarAs(t, Agent, handler)
}

func fakeCalendarAs(t *testing.T, identity Identity,
	handler func(w http.ResponseWriter, r *http.Request)) *Calendar {

	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("content-type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
			return
		}
		if r.Header.Get("authorization") != "Bearer access-1" {
			t.Errorf("%s went out without the bearer", r.URL.Path)
		}
		w.Header().Set("content-type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &Calendar{Client: &Client{
		Identity:   identity,
		Credential: Credential{RefreshToken: "refresh-value"},
		OAuth:      OAuthClient{ID: "test-client"},
		TokenURL:   server.URL + "/token",
		APIBase:    server.URL,
		HTTP:       server.Client(),
	}}
}

func TestEveryCalendarThisAccountCanSeeIsListedAndADeletedOneIsNot(t *testing.T) {
	calendar := fakeCalendar(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar/v3/users/me/calendarList" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(calendarListBody))
	})
	listed, err := calendar.ListCalendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 {
		t.Fatalf("calendars = %+v", listed)
	}
	if !listed[0].Primary || listed[0].ID != "agent@errata.example" {
		t.Errorf("the agent's own = %+v", listed[0])
	}

	if listed[1].Summary != "Alex" || listed[1].AccessRole != "reader" {
		t.Errorf("the shared one = %+v", listed[1])
	}
}

func TestAWindowIsAskedOfEveryCalendarAndMergedSoonestFirst(t *testing.T) {
	queries := map[string]url.Values{}
	calendar := fakeCalendar(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			_, _ = w.Write([]byte(calendarListBody))
		case strings.Contains(r.URL.Path, "alex@example.com"):
			queries["alex"] = r.URL.Query()
			_, _ = w.Write([]byte(ownerEventsBody))
		case strings.Contains(r.URL.Path, "agent@errata.example"):
			queries["agent"] = r.URL.Query()
			_, _ = w.Write([]byte(agentEventsBody))
		default:
			t.Errorf("path = %s", r.URL.Path)
		}
	})
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	events, err := calendar.Events(context.Background(), Query{
		From: from, To: from.AddDate(0, 0, 30), Text: "flight", Zone: zone,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"alex", "agent"} {
		q := queries[name]
		if q.Get("singleEvents") != "true" || q.Get("orderBy") != "startTime" {
			t.Errorf("%s: recurrence = %v", name, q)
		}
		if q.Get("timeMin") != from.Format(time.RFC3339) ||
			q.Get("timeMax") != from.AddDate(0, 0, 30).Format(time.RFC3339) {
			t.Errorf("%s: window = %v", name, q)
		}
		if q.Get("q") != "flight" {
			t.Errorf("%s: q = %q", name, q.Get("q"))
		}
	}

	if len(events) != 4 {
		t.Fatalf("events = %+v", events)
	}

	if events[0].ID != "own-1" || events[1].ID != "trip-1" || events[2].ID != "flight-1" {
		t.Errorf("order = %s, %s, %s", events[0].ID, events[1].ID, events[2].ID)
	}
	gone := events[3]
	if gone.ID != "gone-1" || gone.Status != "cancelled" {
		t.Errorf("the cancelled event came back as %+v, want gone-1 marked cancelled", gone)
	}

	flight := events[2]
	if flight.Calendar != "Alex" || flight.CalendarID != "alex@example.com" {
		t.Errorf("calendar = %q / %q", flight.Calendar, flight.CalendarID)
	}
	if flight.EventType != "fromGmail" || flight.Creator != "alex@example.com" {
		t.Errorf("provenance = %+v", flight)
	}
	if flight.SourceURL != "https://mail.google.com/mail/u/0/#all/abc" ||
		flight.SourceTitle != "Your Delta receipt" {
		t.Errorf("source = %q / %q", flight.SourceURL, flight.SourceTitle)
	}
	if flight.HTMLLink != "https://www.google.com/calendar/event?eid=flight1" {
		t.Errorf("link = %q", flight.HTMLLink)
	}

	if got := flight.Start.In(zone).Format("2006-01-02 15:04"); got != "2026-09-10 18:15" {
		t.Errorf("departure = %s", got)
	}
	if got := flight.End.In(zone).Format("2006-01-02 15:04"); got != "2026-09-11 00:40" {
		t.Errorf("arrival = %s", got)
	}
	if flight.AllDay {
		t.Error("a timed flight was read as all-day")
	}

	trip := events[1]
	if !trip.AllDay || trip.StartRaw != "2026-09-10" || trip.EndRaw != "2026-09-14" {
		t.Errorf("all-day = %+v", trip)
	}
	if got := trip.Start.Format("2006-01-02 15:04 MST"); got != "2026-09-10 00:00 EDT" {
		t.Errorf("all-day start = %s", got)
	}
}

func TestOneNamedCalendarIsAskedWithoutListingThemAll(t *testing.T) {
	listed := 0
	calendar := fakeCalendar(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/calendarList") {
			listed++
			_, _ = w.Write([]byte(calendarListBody))
			return
		}
		_, _ = w.Write([]byte(agentEventsBody))
	})
	events, err := calendar.Events(context.Background(), Query{
		Calendar: "agent@errata.example", Zone: time.UTC,
	})
	if err != nil {
		t.Fatal(err)
	}
	if listed != 0 {
		t.Errorf("a named calendar listed them all %d times", listed)
	}
	if len(events) != 1 || events[0].ID != "own-1" {
		t.Errorf("events = %+v", events)
	}
}

func TestAGoogleRefusalIsSaidPlainlyAndCarriesNoToken(t *testing.T) {
	calendar := fakeCalendar(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,` +
			`"message":"Request had insufficient authentication scopes.","status":"PERMISSION_DENIED"}}`))
	})
	_, err := calendar.Events(context.Background(), Query{Zone: time.UTC})
	if err == nil {
		t.Fatal("a 403 read as events")
	}
	if !strings.Contains(err.Error(), "insufficient authentication scopes") {
		t.Errorf("the reason is missing: %v", err)
	}
	if strings.Contains(err.Error(), "access-1") || strings.Contains(err.Error(), "refresh-value") {
		t.Errorf("a token is in the error: %v", err)
	}
}

func TestBothIdentitiesAreReadAndTheSameEventIsListedOnce(t *testing.T) {

	const ownerList = `{"items":[
	  {"id":"alex@example.com","summary":"Alex","primary":true,"accessRole":"owner"}
	]}`
	const ownerOnly = `{"summary":"Alex","items":[
	  {"id":"flight-1","summary":"Delta 2145 JFK to LAX","status":"confirmed",
	   "start":{"dateTime":"2026-09-10T18:15:00-04:00"},
	   "end":{"dateTime":"2026-09-10T21:40:00-07:00"}},
	  {"id":"private-1","summary":"Dentist","status":"confirmed",
	   "start":{"dateTime":"2026-09-09T08:00:00-04:00"},
	   "end":{"dateTime":"2026-09-09T09:00:00-04:00"}}
	]}`
	agent := fakeCalendarAs(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			_, _ = w.Write([]byte(calendarListBody))
		case strings.Contains(r.URL.Path, "alex@example.com"):
			_, _ = w.Write([]byte(ownerEventsBody))
		default:
			_, _ = w.Write([]byte(agentEventsBody))
		}
	})
	owner := fakeCalendarAs(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/calendarList") {
			_, _ = w.Write([]byte(ownerList))
			return
		}
		_, _ = w.Write([]byte(ownerOnly))
	})

	zone := time.UTC
	both := Calendars{Agent: agent, Owner: owner}
	if got := both.Which(); len(got) != 2 || got[0] != Agent || got[1] != Owner {
		t.Fatalf("Which = %v", got)
	}
	events, problems := both.Events(context.Background(), Query{Zone: zone})
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}

	ids := []string{}
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	if strings.Join(ids, ",") != "own-1,private-1,trip-1,flight-1,gone-1" {
		t.Errorf("merged = %v", ids)
	}

	for _, event := range events {
		switch event.ID {
		case "flight-1", "own-1", "trip-1":
			if event.Identity != Agent {
				t.Errorf("%s came through the %s", event.ID, event.Identity)
			}
		case "private-1":
			if event.Identity != Owner {
				t.Errorf("%s came through the %s", event.ID, event.Identity)
			}
		}
	}
}

func TestOneExpiredSignInStillAnswersWithWhatTheOtherCouldSee(t *testing.T) {
	agent := fakeCalendarAs(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/calendarList") {
			_, _ = w.Write([]byte(`{"items":[{"id":"agent@errata.example","primary":true}]}`))
			return
		}
		_, _ = w.Write([]byte(agentEventsBody))
	})
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(dead.Close)
	owner := &Calendar{Client: &Client{
		Identity:   Owner,
		Credential: Credential{RefreshToken: "revoked"},
		OAuth:      OAuthClient{ID: "test-client"},
		TokenURL:   dead.URL, APIBase: dead.URL, HTTP: dead.Client(),
	}}

	events, problems := Calendars{Agent: agent, Owner: owner}.
		Events(context.Background(), Query{Zone: time.UTC})
	if len(events) != 1 || events[0].ID != "own-1" {
		t.Errorf("events = %+v", events)
	}
	if len(problems) != 1 || !errors.Is(problems[0], ErrExpired) {
		t.Fatalf("problems = %v", problems)
	}
	if said := problems[0].Error(); said != "Google sign-in for owner has expired" {
		t.Errorf("the refusal says more than what happened: %v", said)
	}
}

func TestAnIdentityWithoutTheCalendarScopeHasNoCalendar(t *testing.T) {
	t.Setenv(ClientFileEnv, writeClient(t, clientJSON))
	db := testStore(t)
	if _, err := Save(db, Agent, Credential{RefreshToken: "r", Account: "agent@errata.example",
		Scopes: []string{ScopeGmailReadonly}}); err != nil {
		t.Fatal(err)
	}
	if _, found := OpenCalendar(db, Agent); found {
		t.Error("a mail-only grant opened a calendar")
	}
	if len(OpenCalendars(db)) != 0 {
		t.Error("a mail-only grant is in the calendar set")
	}
	if _, err := Save(db, Owner, Credential{RefreshToken: "r", Account: "c@example.com",
		Scopes: []string{ScopeCalendarReadonly}}); err != nil {
		t.Fatal(err)
	}
	set := OpenCalendars(db)
	if len(set) != 1 || set[Owner] == nil {
		t.Errorf("calendars = %v", set.Which())
	}
	if set[Owner].Identity() != Owner {
		t.Errorf("identity = %q", set[Owner].Identity())
	}
}
