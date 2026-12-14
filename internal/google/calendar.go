package google

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/store"
)

type Event struct {
	ID string

	Calendar   string
	CalendarID string
	Summary    string

	Start  time.Time
	End    time.Time
	AllDay bool

	StartRaw    string
	EndRaw      string
	Location    string
	Description string
	HTMLLink    string
	Updated     string
	Status      string

	EventType string

	SourceURL   string
	SourceTitle string

	Creator   string
	Organizer string

	Identity Identity
}

type Calendar struct{ Client *Client }

func (c *Calendar) Identity() Identity { return c.Client.identityOr() }

func OpenCalendar(db *store.Store, identity Identity) (*Calendar, bool) {
	credential, found := Stored(db, identity)
	if !found || !credential.Has(ScopeCalendarReadonly) {
		return nil, false
	}
	client, found := Open(db, identity)
	if !found {
		return nil, false
	}
	return &Calendar{Client: client}, true
}

type Calendars map[Identity]*Calendar

func OpenCalendars(db *store.Store) Calendars {
	out := Calendars{}
	for _, identity := range Identities {
		if calendar, found := OpenCalendar(db, identity); found {
			out[identity] = calendar
		}
	}
	return out
}

func (c Calendars) Which() []Identity {
	out := make([]Identity, 0, len(c))
	for _, identity := range Identities {
		if c[identity] != nil {
			out = append(out, identity)
		}
	}
	return out
}

func (c Calendars) Events(ctx context.Context, q Query) ([]Event, []error) {
	out := []Event{}
	seen := map[string]bool{}
	problems := []error{}
	for _, identity := range c.Which() {
		events, err := c[identity].Events(ctx, q)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		for _, event := range events {
			if event.ID != "" && seen[event.ID] {
				continue
			}
			seen[event.ID] = true
			out = append(out, event)
		}
	}
	sortEvents(out)
	return out, problems
}

type CalendarList struct {
	ID      string
	Summary string

	Primary    bool
	AccessRole string
}

type calendarListResponse struct {
	Items []struct {
		ID              string `json:"id"`
		Summary         string `json:"summary"`
		SummaryOverride string `json:"summaryOverride"`
		Primary         bool   `json:"primary"`
		AccessRole      string `json:"accessRole"`
		Deleted         bool   `json:"deleted"`
		Hidden          bool   `json:"hidden"`
	} `json:"items"`
	NextPageToken string `json:"nextPageToken"`
}

func (c *Calendar) ListCalendars(ctx context.Context) ([]CalendarList, error) {
	out := []CalendarList{}
	page := ""
	for {
		query := url.Values{"maxResults": {"250"}, "showDeleted": {"false"}}
		if page != "" {
			query.Set("pageToken", page)
		}
		var answer calendarListResponse
		if err := c.Client.get(ctx, "/calendar/v3/users/me/calendarList", query, &answer); err != nil {
			return nil, err
		}
		for _, item := range answer.Items {
			if item.Deleted || strings.TrimSpace(item.ID) == "" {
				continue
			}
			name := item.SummaryOverride
			if strings.TrimSpace(name) == "" {
				name = item.Summary
			}
			if strings.TrimSpace(name) == "" {
				name = item.ID
			}
			out = append(out, CalendarList{
				ID: item.ID, Summary: name,
				Primary: item.Primary, AccessRole: item.AccessRole,
			})
		}
		page = answer.NextPageToken
		if page == "" {
			return out, nil
		}
	}
}

type Query struct {
	Calendar string
	From     time.Time
	To       time.Time

	Text string

	Zone *time.Location

	Max int
}

const DefaultMaxEvents = 250

type eventsResponse struct {
	Summary  string `json:"summary"`
	TimeZone string `json:"timeZone"`
	Items    []struct {
		ID          string `json:"id"`
		Summary     string `json:"summary"`
		Description string `json:"description"`
		Location    string `json:"location"`
		HTMLLink    string `json:"htmlLink"`
		Updated     string `json:"updated"`
		Status      string `json:"status"`
		EventType   string `json:"eventType"`
		Start       struct {
			DateTime string `json:"dateTime"`
			Date     string `json:"date"`
			TimeZone string `json:"timeZone"`
		} `json:"start"`
		End struct {
			DateTime string `json:"dateTime"`
			Date     string `json:"date"`
			TimeZone string `json:"timeZone"`
		} `json:"end"`
		Source *struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"source"`
		Creator *struct {
			Email string `json:"email"`
		} `json:"creator"`
		Organizer *struct {
			Email string `json:"email"`
		} `json:"organizer"`
	} `json:"items"`
	NextPageToken string `json:"nextPageToken"`
}

func (c *Calendar) Events(ctx context.Context, q Query) ([]Event, error) {
	zone := q.Zone
	if zone == nil {
		zone = time.UTC
	}
	wanted := []CalendarList{}
	if strings.TrimSpace(q.Calendar) != "" {
		wanted = append(wanted, CalendarList{ID: strings.TrimSpace(q.Calendar),
			Summary: strings.TrimSpace(q.Calendar)})
	} else {
		listed, err := c.ListCalendars(ctx)
		if err != nil {
			return nil, err
		}
		wanted = listed
	}
	out := []Event{}
	for _, calendar := range wanted {
		events, err := c.events(ctx, calendar, q, zone)
		if err != nil {
			return nil, err
		}
		out = append(out, events...)
	}
	sortEvents(out)
	return out, nil
}

func sortEvents(out []Event) {
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		if out[i].CalendarID != out[j].CalendarID {
			return out[i].CalendarID < out[j].CalendarID
		}
		return out[i].ID < out[j].ID
	})
}

func (c *Calendar) events(ctx context.Context, calendar CalendarList, q Query,
	zone *time.Location) ([]Event, error) {

	limit := q.Max
	if limit <= 0 {
		limit = DefaultMaxEvents
	}
	out := []Event{}
	page := ""
	for {
		query := url.Values{
			"singleEvents": {"true"},
			"orderBy":      {"startTime"},
			"maxResults":   {strconv.Itoa(limit)},

			"showDeleted": {"true"},
		}
		if !q.From.IsZero() {
			query.Set("timeMin", q.From.Format(time.RFC3339))
		}
		if !q.To.IsZero() {
			query.Set("timeMax", q.To.Format(time.RFC3339))
		}
		if text := strings.TrimSpace(q.Text); text != "" {
			query.Set("q", text)
		}
		if page != "" {
			query.Set("pageToken", page)
		}
		var answer eventsResponse
		path := "/calendar/v3/calendars/" + url.PathEscape(calendar.ID) + "/events"
		if err := c.Client.get(ctx, path, query, &answer); err != nil {
			return nil, err
		}
		name := calendar.Summary
		if strings.TrimSpace(answer.Summary) != "" {
			name = answer.Summary
		}
		for _, item := range answer.Items {

			event := Event{
				ID: item.ID, Calendar: name, CalendarID: calendar.ID,
				Identity: c.Client.identityOr(),
				Summary:  item.Summary, Description: item.Description,
				Location: item.Location, HTMLLink: item.HTMLLink,
				Updated: item.Updated, Status: item.Status, EventType: item.EventType,
			}
			event.Start, event.StartRaw, event.AllDay = when(item.Start.DateTime, item.Start.Date, zone)
			event.End, event.EndRaw, _ = when(item.End.DateTime, item.End.Date, zone)
			if item.Source != nil {
				event.SourceURL, event.SourceTitle = item.Source.URL, item.Source.Title
			}
			if item.Creator != nil {
				event.Creator = item.Creator.Email
			}
			if item.Organizer != nil {
				event.Organizer = item.Organizer.Email
			}
			out = append(out, event)
		}
		page = answer.NextPageToken
		if page == "" || len(out) >= limit {
			return out, nil
		}
	}
}

func when(dateTime, date string, zone *time.Location) (time.Time, string, bool) {
	if strings.TrimSpace(dateTime) != "" {
		at, err := time.Parse(time.RFC3339, dateTime)
		if err != nil {
			return time.Time{}, dateTime, false
		}
		return at.In(zone), dateTime, false
	}
	if strings.TrimSpace(date) == "" {
		return time.Time{}, "", false
	}
	at, err := time.ParseInLocation("2006-01-02", date, zone)
	if err != nil {
		return time.Time{}, date, true
	}
	return at, date, true
}

func OpenCalendarWriter(db *store.Store, identity Identity) (*Calendar, bool) {
	credential, found := Stored(db, identity)
	if !found || !credential.Has(ScopeCalendarEvents) {
		return nil, false
	}
	client, found := Open(db, identity)
	if !found {
		return nil, false
	}
	return &Calendar{Client: client}, true
}

func OpenCalendarWriters(db *store.Store) Calendars {
	out := Calendars{}
	for _, identity := range Identities {
		if calendar, found := OpenCalendarWriter(db, identity); found {
			out[identity] = calendar
		}
	}
	return out
}

type NewEvent struct {
	Calendar string
	Title    string

	// Start and End are RFC 3339 times, or dates when AllDay is set; an all-day End
	// is the day after the last day, as Google reads it.
	Start  string
	End    string
	AllDay bool
	Zone   string

	Location    string
	Description string
}

type eventRequest struct {
	Summary     string    `json:"summary"`
	Location    string    `json:"location,omitempty"`
	Description string    `json:"description,omitempty"`
	Start       eventTime `json:"start"`
	End         eventTime `json:"end"`
}

type eventTime struct {
	DateTime string `json:"dateTime,omitempty"`
	Date     string `json:"date,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type eventCreated struct {
	ID       string `json:"id"`
	HTMLURL  string `json:"htmlLink"`
	Summary  string `json:"summary"`
	Location string `json:"location"`
}

func (c *Calendar) Insert(ctx context.Context, event NewEvent) (Event, error) {
	id := strings.TrimSpace(event.Calendar)
	if id == "" {
		id = "primary"
	}
	at := func(value string) eventTime {
		if event.AllDay {
			return eventTime{Date: value}
		}
		return eventTime{DateTime: value, TimeZone: event.Zone}
	}
	var created eventCreated
	err := c.Client.post(ctx, c.Client.apiBase(),
		"/calendar/v3/calendars/"+url.PathEscape(id)+"/events", nil,
		eventRequest{
			Summary:     event.Title,
			Location:    event.Location,
			Description: event.Description,
			Start:       at(event.Start),
			End:         at(event.End),
		}, &created)
	if err != nil {
		return Event{}, err
	}
	return Event{
		ID: created.ID, Summary: created.Summary, HTMLLink: created.HTMLURL,
		Location: created.Location, CalendarID: id, Identity: c.Identity(),
	}, nil
}

func (c *Calendar) Account() string { return c.Client.Credential.Account }
