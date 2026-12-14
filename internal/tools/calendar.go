package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/google"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const CalendarWindow = 30 * 24 * time.Hour

const CalendarShown = 40

const CalendarDescriptionChars = 600

func CalendarCall(ctx context.Context, calendars google.Calendars, timezone string,
	args json.RawMessage) string {

	var in schema.CalendarArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.CalendarResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return ReadCalendar(ctx, calendars, timezone, in)
}

const ErrNoCalendar = "this agent has no Google sign-in that can read a calendar"

func ReadCalendar(ctx context.Context, calendars google.Calendars, timezone string,
	in schema.CalendarArgs) string {

	refuse := func(reason, detail string) string {
		return schema.Answer(schema.CalendarResult{Status: schema.StatusRefused,
			Reason: reason, Detail: detail})
	}
	if len(calendars) == 0 {
		return refuse(schema.ReasonNotOnThisServer, ErrNoCalendar)
	}
	zone := zoneOf(timezone)
	now := time.Now().In(zone)
	from, err := calendarTime(in.From, zone, startOfDay(now))
	if err != nil {
		return refuse(schema.ReasonBadArguments, "`from` "+err.Error())
	}
	to, err := calendarTime(in.To, zone, from.Add(CalendarWindow))
	if err != nil {
		return refuse(schema.ReasonBadArguments, "`to` "+err.Error())
	}
	if !to.After(from) {
		return refuse(schema.ReasonBadArguments, fmt.Sprintf(
			"the window ends before it starts: %s to %s",
			from.Format(time.RFC3339), to.Format(time.RFC3339)))
	}
	query := strings.TrimSpace(in.Query)
	events, problems := calendars.Events(ctx, google.Query{
		Calendar: strings.TrimSpace(in.Calendar),
		From:     from, To: to,
		Text: query,
		Zone: zone,
	})

	whole := len(problems) == len(calendars)
	return schema.Answer(CalendarAnswer(events, from, to, zone, query, problems, whole))
}

func CalendarAnswer(events []google.Event, from, to time.Time, zone *time.Location,
	query string, problems []error, allGone bool) schema.CalendarResult {

	out := schema.CalendarResult{
		Status: schema.StatusOK,
		From:   from.In(zone).Format(calendarDayFormat),
		To:     to.In(zone).Format(calendarDayFormat),
		Zone:   zone.String(), Query: query, Found: len(events),
	}
	if allGone && len(problems) > 0 {
		out.Status, out.Reason = schema.StatusError, schema.ReasonProviderError
		out.Detail, out.Found = problems[0].Error(), 0
		return out
	}
	shown := events
	if len(shown) > CalendarShown {
		shown, out.Status = shown[:CalendarShown], schema.StatusCut
	}
	out.Shown = len(shown)
	if len(shown) > 0 {
		out.Events = CalendarText(shown, zone)
	}
	out.Problems = said(problems)
	return out
}

func CalendarText(events []google.Event, zone *time.Location) string {
	var b strings.Builder
	via := identitiesIn(events) > 1
	for _, event := range events {
		b.WriteString(calendarBlock(event, zone, via))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func identitiesIn(events []google.Event) int {
	seen := map[google.Identity]bool{}
	for _, event := range events {
		if event.Identity != "" {
			seen[event.Identity] = true
		}
	}
	return len(seen)
}

const calendarDayFormat = "Mon Jan 2 2006"

const calendarTimeFormat = "Mon Jan 2 2006, 3:04 PM MST"

func calendarBlock(event google.Event, zone *time.Location, via bool) string {
	var b strings.Builder
	attrs := fmt.Sprintf("id=%q calendar=%q", event.ID, event.Calendar)
	if via && event.Identity != "" {
		attrs += fmt.Sprintf(" via=%q", event.Identity)
	}

	if status := oneLine(event.Status); status != "" {
		attrs += fmt.Sprintf(" status=%q", status)
	}
	fmt.Fprintf(&b, "<event %s>\n", attrs)
	title := strings.TrimSpace(event.Summary)
	if title == "" {
		title = "(no title)"
	}
	fmt.Fprintf(&b, "%s\n%s\n", oneLine(title), calendarWhen(event, zone))
	if where := oneLine(event.Location); where != "" {
		fmt.Fprintf(&b, "where: %s\n", where)
	}

	who := []string{}
	if event.Organizer != "" {
		who = append(who, "organizer "+event.Organizer)
	}
	if event.Creator != "" && event.Creator != event.Organizer {
		who = append(who, "created by "+event.Creator)
	}
	if event.EventType != "" && event.EventType != "default" {
		who = append(who, "type "+event.EventType)
	}
	if event.SourceTitle != "" || event.SourceURL != "" {
		who = append(who, strings.TrimSpace("from "+event.SourceTitle+" "+event.SourceURL))
	}
	if len(who) > 0 {
		fmt.Fprintf(&b, "%s\n", strings.Join(who, " · "))
	}
	if event.Updated != "" {
		fmt.Fprintf(&b, "last changed: %s\n", event.Updated)
	}
	if event.HTMLLink != "" {
		fmt.Fprintf(&b, "%s\n", event.HTMLLink)
	}
	if body := clip(oneLine(event.Description), CalendarDescriptionChars); body != "" {
		fmt.Fprintf(&b, "%s\n", body)
	}
	b.WriteString("</event>\n")
	return b.String()
}

func calendarWhen(event google.Event, zone *time.Location) string {
	if event.AllDay {
		start := event.Start.In(zone)
		last := event.End.In(zone).AddDate(0, 0, -1)
		if !last.After(start) {
			return "all day, " + start.Format(calendarDayFormat)
		}
		return fmt.Sprintf("all day, %s to %s",
			start.Format(calendarDayFormat), last.Format(calendarDayFormat))
	}
	if event.Start.IsZero() {
		return "when: " + strings.TrimSpace(event.StartRaw+" to "+event.EndRaw)
	}
	start := event.Start.In(zone)
	if event.End.IsZero() {
		return start.Format(calendarTimeFormat)
	}
	end := event.End.In(zone)
	if start.Year() == end.Year() && start.YearDay() == end.YearDay() {
		return start.Format(calendarTimeFormat) + " – " + end.Format("3:04 PM MST")
	}
	return start.Format(calendarTimeFormat) + " – " + end.Format(calendarTimeFormat)
}

func calendarTime(raw string, zone *time.Location, fallback time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if at, err := time.Parse(time.RFC3339, raw); err == nil {
		return at.In(zone), nil
	}
	if at, err := time.ParseInLocation("2006-01-02", raw, zone); err == nil {
		return at, nil
	}
	return time.Time{}, fmt.Errorf("is not a date this reads: %q; it reads a date like "+
		"2026-09-04 or a full time like 2026-09-04T18:15:00-04:00", raw)
}

func startOfDay(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
}

func zoneOf(timezone string) *time.Location {
	name := strings.TrimSpace(timezone)
	if name == "" {
		return time.UTC
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return zone
}

func OwnerZone(db *store.Store) string {
	if db == nil {
		return ""
	}
	owner, err := db.GetOwner()
	if err != nil {
		return ""
	}
	return owner.Timezone
}

func clip(text string, n int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

const ErrNoCalendarWriter = "this agent has no Google sign-in that can write the owner's calendar"

func CalendarAddCall(ctx context.Context, writer *google.Calendar, timezone string,
	args json.RawMessage) string {

	refuse := func(detail string) string {
		return schema.Answer(schema.CalendarAddResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments, Detail: detail})
	}
	var in schema.CalendarAddArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return refuse(err.Error())
		}
	}
	if writer == nil {
		return schema.Answer(schema.CalendarAddResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer, Detail: ErrNoCalendarWriter})
	}
	title := oneLine(in.Title)
	if title == "" {
		return refuse("`title` is empty")
	}
	zone := zoneOf(timezone)
	event, err := newEvent(in, zone)
	if err != nil {
		return refuse(err.Error())
	}
	event.Title = title

	created, err := writer.Insert(ctx, event.NewEvent)
	if err != nil {
		return schema.Answer(schema.CalendarAddResult{Status: schema.StatusError,
			Reason: schema.ReasonProviderError, Detail: err.Error()})
	}
	saved := strings.TrimSpace(created.Summary)
	if saved == "" {
		saved = title
	}
	return schema.Answer(schema.CalendarAddResult{
		Status: schema.StatusOK, Title: saved,
		When: calendarWhen(google.Event{Start: event.start, End: event.end,
			AllDay: event.AllDay}, zone),
		Location: strings.TrimSpace(created.Location),
		Calendar: writer.Account(), Link: created.HTMLLink,
	})
}

type addedEvent struct {
	google.NewEvent
	start, end time.Time
}

const (
	calendarDate      = "2006-01-02"
	calendarLocalTime = "2006-01-02T15:04"
)

// newEvent reads a time without an offset in the owner's zone; an all-day end is the
// last day, and Google's is the day after it.
func newEvent(in schema.CalendarAddArgs, zone *time.Location) (addedEvent, error) {
	start, allDay, err := addTime(in.Start, zone)
	if err != nil {
		return addedEvent{}, fmt.Errorf("`start` %w", err)
	}
	end := start.Add(time.Hour)
	if allDay {
		end = start.AddDate(0, 0, 1)
	}
	if raw := strings.TrimSpace(in.End); raw != "" {
		at, endAllDay, err := addTime(raw, zone)
		if err != nil {
			return addedEvent{}, fmt.Errorf("`end` %w", err)
		}
		if endAllDay != allDay {
			return addedEvent{}, fmt.Errorf("`start` and `end` are not the same shape: "+
				"%q and %q; both are dates or both are times", in.Start, raw)
		}
		end = at
		if allDay {
			end = at.AddDate(0, 0, 1)
		}
	}
	if !end.After(start) {
		return addedEvent{}, fmt.Errorf("the event ends before it starts: %q to %q",
			in.Start, in.End)
	}
	out := addedEvent{start: start, end: end, NewEvent: google.NewEvent{
		AllDay: allDay, Zone: zone.String(),
		Location: oneLine(in.Location), Description: strings.TrimSpace(in.Notes),
	}}
	if allDay {
		out.Start, out.End, out.Zone = start.Format(calendarDate), end.Format(calendarDate), ""
	} else {
		out.Start, out.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	}
	return out, nil
}

func addTime(raw string, zone *time.Location) (time.Time, bool, error) {
	raw = strings.TrimSpace(raw)
	if at, err := time.Parse(time.RFC3339, raw); err == nil {
		return at.In(zone), false, nil
	}
	for _, layout := range []string{calendarLocalTime, calendarLocalTime + ":05"} {
		if at, err := time.ParseInLocation(layout, raw, zone); err == nil {
			return at, false, nil
		}
	}
	if at, err := time.ParseInLocation(calendarDate, raw, zone); err == nil {
		return at, true, nil
	}
	return time.Time{}, false, fmt.Errorf("is not a time this reads: %q; it reads "+
		"2026-10-12T15:00, 2026-10-12T15:00:00-07:00 or 2026-10-12", raw)
}
