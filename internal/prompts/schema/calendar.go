package schema

const CalendarEvents = "calendar_events"

type CalendarArgs struct {
	From     string `json:"from" null:"" desc:"The start of the window, as 2026-09-04 or a full RFC 3339 time. Null is today."`
	To       string `json:"to" null:"" desc:"The end of the window, same shape. Null is thirty days after the start."`
	Query    string `json:"query" null:"" desc:"Words to match against an event's text — an airline, a city, a person. Null is everything in the window."`
	Calendar string `json:"calendar" null:"" desc:"One calendar's id, from an earlier answer. Null is every calendar you can see, merged."`
}

var CalendarTool = Def{
	Name: CalendarEvents,
	Text: "Read the calendar: the owner's own calendars as shared with you, plus " +
		"this agent's. Use it when the ask is about a time, a trip, a flight or a " +
		"booking the owner already has. A flight confirmation that Gmail filed is an " +
		"event here, with the flight number, the times, the terminal and the " +
		"confirmation code on it. It only reads. " +
		"It shows the first forty events, soonest first, " +
		"and says so where it has more. Each event's description is cut short. It " +
		"merges every calendar the signed-in accounts can see. An account with no " +
		"grant to read calendars is left out, and the answer does not say that it was " +
		"left out. An empty window does not prove the owner has nothing on. An event " +
		"is what Google last held. It does not prove a flight, a room or a booking " +
		"still stands, so read the airline or the vendor for that.",
	Args:   CalendarArgs{},
	Result: CalendarResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | Trails,
}

type CalendarResult struct {
	Status   string   `json:"status" enum:"ok|cut|refused|error" desc:"ok: every event in the window is in events. cut: the first forty events are in events; more are in the window. refused: the call did not match its shape, or this server has no Google sign-in. error: no calendar answered."`
	Reason   string   `json:"reason,omitempty" enum:"bad_arguments|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	From     string   `json:"from,omitempty" desc:"The start of the window, in the owner's time zone."`
	To       string   `json:"to,omitempty" desc:"The end of the window."`
	Zone     string   `json:"zone,omitempty" desc:"The time zone of both."`
	Query    string   `json:"query,omitempty" desc:"The query words that narrowed the window, when the call gave any."`
	Found    int      `json:"found,omitempty" desc:"The number of events in the window."`
	Shown    int      `json:"shown,omitempty" desc:"The number of events included."`
	Events   string   `json:"events,omitempty" desc:"The events themselves, soonest first, one block each."`
	Problems []string `json:"problems,omitempty" desc:"The error text from a sign-in that failed while another answered. events holds what the rest saw."`
	Detail   string   `json:"detail,omitempty" desc:"The exact error text from Google."`
}

const CalendarAdd = "calendar_add"

type CalendarAddArgs struct {
	Title    string `json:"title" desc:"The event's title, as it shows on the calendar."`
	Start    string `json:"start" desc:"When it starts: a time in the owner's zone like 2026-10-12T15:00, a full time like 2026-10-12T15:00:00-07:00, or a date like 2026-10-12 for an event that lasts all day."`
	End      string `json:"end" null:"" desc:"When it ends, in the same shape as start. For a date, the last day of the event. Null is one hour after a time, or the same day for a date."`
	Location string `json:"location" null:"" desc:"An address or a place name. Null leaves the location empty."`
	Notes    string `json:"notes" null:"" desc:"The event's description: a confirmation code, a link, a number to call. Null leaves it empty."`
}

var CalendarAddTool = Def{
	Name: CalendarAdd,
	Text: "Add one event to the owner's own Google calendar. Use it when the owner " +
		"asks for something to go on their calendar. Their ask is their yes. The " +
		"event goes on their calendar only, with no guests. After it is added, tell " +
		"the owner the title and the time from the answer. Each call adds a new " +
		"event, so the same call twice puts the event on the calendar twice. Read " +
		"the calendar with " + CalendarEvents + " first when the event may be there " +
		"already.",
	Args:   CalendarAddArgs{},
	Result: CalendarAddResult{},
	Seats:  Agent,
}

type CalendarAddResult struct {
	Status   string `json:"status" enum:"ok|refused|error" desc:"ok: the event is on the owner's calendar. refused: the call did not match its shape, or this server has no sign-in that can write the owner's calendar. Nothing was added. error: Google answered with an error, or did not answer. The event may or may not be on the calendar."`
	Reason   string `json:"reason,omitempty" enum:"bad_arguments|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	Title    string `json:"title,omitempty" desc:"The title Google saved."`
	When     string `json:"when,omitempty" desc:"The start and the end, in the owner's time zone."`
	Location string `json:"location,omitempty" desc:"The location Google saved."`
	Calendar string `json:"calendar,omitempty" desc:"The Google account whose calendar holds the event."`
	Link     string `json:"link,omitempty" desc:"The event's page on Google Calendar."`
	Detail   string `json:"detail,omitempty" desc:"The exact error text from Google, or the part of the call that did not read."`
}
