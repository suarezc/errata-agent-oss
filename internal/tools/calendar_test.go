package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func easternZone(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

func sampleEvents(zone *time.Location) []google.Event {
	return []google.Event{
		{
			ID: "trip-1", Calendar: "Alex", CalendarID: "alex@example.com",
			Summary: "Los Angeles", AllDay: true,
			Start:    time.Date(2026, 9, 10, 0, 0, 0, 0, zone),
			End:      time.Date(2026, 9, 14, 0, 0, 0, 0, zone),
			StartRaw: "2026-09-10", EndRaw: "2026-09-14",
		},
		{
			ID: "flight-1", Calendar: "Alex", CalendarID: "alex@example.com",
			Summary:     "Delta 2145 JFK to LAX",
			Location:    "John F. Kennedy International Airport",
			Description: "Confirmation code ABC123. Seat 14A. Terminal 4, gate B22.",
			HTMLLink:    "https://www.google.com/calendar/event?eid=flight1",
			Updated:     "2026-08-30T11:00:00.000Z",
			EventType:   "fromGmail",
			SourceURL:   "https://mail.google.com/mail/u/0/#all/abc",
			SourceTitle: "Your Delta receipt",
			Creator:     "alex@example.com", Organizer: "alex@example.com",
			Start: time.Date(2026, 9, 10, 18, 15, 0, 0, zone),
			End:   time.Date(2026, 9, 11, 0, 40, 0, 0, zone),
		},
	}
}

func TestTheCalendarAnswersOneBlockPerEventWithTheIdAndTheLink(t *testing.T) {
	zone := easternZone(t)
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	out := readCalendar(t, sampleEvents(zone), from, "")
	text := out.Events

	if out.Status != schema.StatusOK || out.Found != 2 || out.Shown != 2 ||
		out.From != "Fri Sep 4 2026" || out.To != "Sun Oct 4 2026" ||
		out.Zone != "America/New_York" {
		t.Errorf("the window is wrong: %+v", out)
	}

	for _, want := range []string{
		`<event id="flight-1" calendar="Alex">`,
		"Delta 2145 JFK to LAX",
		"Thu Sep 10 2026, 6:15 PM EDT – ",
		"where: John F. Kennedy International Airport",
		"organizer alex@example.com",
		"type fromGmail",
		"from Your Delta receipt https://mail.google.com/mail/u/0/#all/abc",
		"last changed: 2026-08-30T11:00:00.000Z",
		"https://www.google.com/calendar/event?eid=flight1",
		"Confirmation code ABC123. Seat 14A. Terminal 4, gate B22.",
		"</event>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "Fri Sep 11 2026, 12:40 AM EDT") {
		t.Errorf("the overnight arrival is not on the next day:\n%s", text)
	}

	if !strings.Contains(text, "all day, Thu Sep 10 2026 to Sun Sep 13 2026") {
		t.Errorf("the all-day span is wrong:\n%s", text)
	}
}

func TestAnEmptyWindowSaysSoAndAQuerySaysWhatItLookedFor(t *testing.T) {
	zone := easternZone(t)
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	out := readCalendar(t, nil, from, "flight")
	if out.Status != schema.StatusOK || out.Found != 0 || out.Events != "" ||
		out.Query != "flight" || out.From != "Fri Sep 4 2026" {
		t.Errorf("empty = %+v", out)
	}
}

func TestOnlyFortyEventsAreShownAndTheCountSaysHowManyThereWere(t *testing.T) {
	zone := easternZone(t)
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	many := make([]google.Event, 0, 45)
	for i := 0; i < 45; i++ {
		many = append(many, google.Event{
			ID:       "e" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
			Calendar: "Alex", Summary: "Something",
			Start: from.Add(time.Duration(i) * time.Hour),
			End:   from.Add(time.Duration(i)*time.Hour + time.Hour),
		})
	}
	out := readCalendar(t, many, from, "")
	if out.Status != schema.StatusCut || out.Found != 45 || out.Shown != CalendarShown {
		t.Errorf("the count is wrong: %+v", out)
	}
	if got := strings.Count(out.Events, "<event "); got != CalendarShown {
		t.Errorf("blocks = %d", got)
	}
}

func TestALongDescriptionIsClipped(t *testing.T) {
	zone := easternZone(t)
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	text := readCalendar(t, []google.Event{{
		ID: "e1", Calendar: "Alex", Summary: "Long one",
		Description: strings.Repeat("x", 2000),
		Start:       from, End: from.Add(time.Hour),
	}}, from, "").Events
	if strings.Contains(text, strings.Repeat("x", CalendarDescriptionChars+1)) {
		t.Error("the description was not clipped")
	}
	if !strings.Contains(text, strings.Repeat("x", CalendarDescriptionChars)+"…") {
		t.Errorf("the clip is the wrong length:\n%s", text)
	}
}

func TestAWindowIsReadAsADateOrAFullTimeAndARubbishOneIsRefused(t *testing.T) {
	zone := easternZone(t)
	at, err := calendarTime("2026-09-10", zone, time.Time{})
	if err != nil || at.Format("2006-01-02 15:04 MST") != "2026-09-10 00:00 EDT" {
		t.Errorf("a date = %v, %v", at, err)
	}
	at, err = calendarTime("2026-09-10T18:15:00-04:00", zone, time.Time{})
	if err != nil || at.Format("15:04 MST") != "18:15 EDT" {
		t.Errorf("a time = %v, %v", at, err)
	}
	fallback := time.Date(2026, 1, 1, 0, 0, 0, 0, zone)
	if at, err := calendarTime("  ", zone, fallback); err != nil || !at.Equal(fallback) {
		t.Errorf("empty = %v, %v", at, err)
	}
	if _, err := calendarTime("next tuesday", zone, time.Time{}); err == nil {
		t.Error("prose was read as a date")
	}
}

func TestWithoutACredentialTheToolIsStillOfferedAndACallToItIsRefused(t *testing.T) {

	offered := false
	for _, def := range schema.Seated(schema.Agent) {
		if def.Name == schema.CalendarEvents {
			offered = true
		}
	}
	if !offered {
		t.Fatal("the calendar is not in the main thread's table")
	}

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	set := &Set{Store: db, TaskID: "t1"}
	out, err := set.Call(context.Background(), schema.CalendarEvents, json.RawMessage(`{"from":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, schema.ReasonNotOnThisServer) ||
		!strings.Contains(out, "no Google sign-in") {
		t.Errorf("the refusal = %q", out)
	}
	if strings.Contains(out, "google-login") || strings.Contains(out, "runs") {
		t.Errorf("the refusal says what to do: %q", out)
	}

	set.Seat = schema.Agent
	out, err = set.Run(context.Background(), "nonsense", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, schema.CalendarEvents) {
		t.Errorf("a server with no credential left the calendar out of the list: %q", out)
	}
	set.Calendar = google.Calendars{google.Agent: {}}
	out, _ = set.Run(context.Background(), "nonsense", "")
	if !strings.Contains(out, schema.CalendarEvents) {
		t.Errorf("a server with a credential did not name the calendar: %q", out)
	}
}

func TestTheDefinitionIsStrictValidAndItsArgumentsAreTheOnesRead(t *testing.T) {
	def := schema.CalendarTool.ToolDef()
	if def.Name != schema.CalendarEvents {
		t.Fatalf("name = %q", def.Name)
	}
	var shape struct {
		Type                 string          `json:"type"`
		AdditionalProperties *bool           `json:"additionalProperties"`
		Required             []string        `json:"required"`
		Properties           map[string]any  `json:"properties"`
		Raw                  json.RawMessage `json:"-"`
	}
	if err := json.Unmarshal(def.Parameters, &shape); err != nil {
		t.Fatal(err)
	}
	if shape.Type != "object" || shape.AdditionalProperties == nil || *shape.AdditionalProperties {
		t.Errorf("the object is not closed: %s", def.Parameters)
	}
	if len(shape.Required) != len(shape.Properties) {
		t.Errorf("required %v against properties %v", shape.Required, shape.Properties)
	}

	var args schema.CalendarArgs
	if err := json.Unmarshal([]byte(`{"from":"2026-09-04","to":"2026-10-04",`+
		`"query":"delta","calendar":"alex@example.com"}`), &args); err != nil {
		t.Fatal(err)
	}
	if args.From != "2026-09-04" || args.To != "2026-10-04" ||
		args.Query != "delta" || args.Calendar != "alex@example.com" {
		t.Errorf("args = %+v", args)
	}

	if len(model.Strictify(def.Parameters)) == 0 {
		t.Error("the schema did not strictify")
	}
}

func TestTheIdentityAnEventCameThroughIsOnTheBlockOnlyWhenThereAreTwo(t *testing.T) {
	zone := easternZone(t)
	from := time.Date(2026, 9, 4, 0, 0, 0, 0, zone)
	events := sampleEvents(zone)
	for i := range events {
		events[i].Identity = google.Agent
	}
	one := readCalendar(t, events, from, "").Events
	if strings.Contains(one, "via=") {
		t.Errorf("one identity and the blocks still say which:\n%s", one)
	}
	if !strings.Contains(one, `<event id="flight-1" calendar="Alex">`) {
		t.Errorf("the block changed shape on a box with one sign-in:\n%s", one)
	}

	events[1].Identity = google.Owner
	two := readCalendar(t, events, from, "").Events
	if !strings.Contains(two, `<event id="flight-1" calendar="Alex" via="owner">`) ||
		!strings.Contains(two, `<event id="trip-1" calendar="Alex" via="agent">`) {
		t.Errorf("two identities and the blocks do not say which:\n%s", two)
	}

	for _, line := range strings.Split(two, "\n") {
		if strings.HasPrefix(line, "<event ") {
			continue
		}
		if strings.Contains(line, "owner") && !strings.Contains(line, "@") {
			t.Errorf("the identity leaked into the prose: %q", line)
		}
	}
}

func readCalendar(t *testing.T, events []google.Event, from time.Time,
	query string) schema.CalendarResult {

	t.Helper()
	zone := from.Location()
	return CalendarAnswer(events, from, from.AddDate(0, 0, 30), zone, query, nil, false)
}

func TestACancelledEventIsShownAndMarkedCancelled(t *testing.T) {
	zone := easternZone(t)
	events := append(sampleEvents(zone), google.Event{
		ID: "gone-1", Calendar: "Alex", CalendarID: "alex@example.com",
		Summary: "Cancelled thing", Status: "cancelled",
		Start: time.Date(2026, 9, 11, 10, 0, 0, 0, zone),
		End:   time.Date(2026, 9, 11, 11, 0, 0, 0, zone),
	})
	text := CalendarText(events, zone)
	if !strings.Contains(text, `<event id="gone-1" calendar="Alex" status="cancelled">`) {
		t.Errorf("the cancelled event is not in the answer as cancelled:\n%s", text)
	}
	if !strings.Contains(text, "Cancelled thing") {
		t.Errorf("the cancelled event has no title in the answer:\n%s", text)
	}
}
