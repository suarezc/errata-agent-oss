package schema

import (
	"encoding/json"
	"strings"
)

const (
	WakeTool   = "wake"
	UnwakeTool = "unwake"

	WakeList = "wake_list"
)

type WakeArgs struct {
	Kind      string `json:"kind" enum:"cadence|clock|exact" desc:"cadence: an interval, where staleness is the only thing that matters and the exact minute does not. clock: a wall-clock time, with a threshold of lateness that does not change the outcome. exact: a wall-clock time where any lateness matters, such as a drop going live or a ping before a call."`
	At        string `json:"at" desc:"The next fire, RFC3339 with the owner's own offset: 2026-11-03T07:00:00-05:00. It has to be ahead of now. On a recurring wake this is the first fire."`
	Every     string `json:"every" null:"" desc:"The interval this re-arms by, written as a duration: 30m, 2h, 24h, 7d. Null for a one-shot, which fires once and then ends itself."`
	Threshold *int   `json:"threshold" null:"" desc:"How many minutes late a fire can be and still mean the same thing. Give 60 on a morning reminder, and 0 where any lateness matters. Null is none given."`
	Prompt    string `json:"prompt" desc:"What the woken turn is for, in your own words, written for yourself at that later moment. It is quoted to that turn word for word, and it is the whole of what that turn is told about why it woke."`
	Trigger   string `json:"trigger" null:"" desc:"The condition the woken turn checks before it acts, written as a state a read can settle: \"the invoice shows paid\". Null where every fire is worth acting on."`
	Entry     string `json:"entry" null:"" desc:"The open entry this wake is for, by its id. The wake is listed under that entry. Null where it is for no entry."`

	Watch       string `json:"watch" null:"" desc:"The thing to check at each fire, and where to read it: a page's address, a fare, a status. Giving it makes this wake a watch, and a watch needs a trigger. Null for a plain wake."`
	Deliverable string `json:"deliverable" null:"" desc:"On a watch, what its worker writes and reports when the trigger holds, such as the new fare with the link. Null on a plain wake."`
	Stop        string `json:"stop" null:"" desc:"On a watch, the condition that ends it, written as a state a read can settle: \"the trip has started\". It is checked at each fire with the trigger, and when it holds the watch comes off the clock. Null where the watch runs until you unwake it."`
}

type UnwakeArgs struct {
	Wake string `json:"wake" desc:"The wake to take off the clock, by the id the standing clock gives it."`
}

// wakeClock is shared with other tool tables.
const wakeClock = wakeFire + wakeWatch + wakeState

// wakeFire and wakeState are wakeClock around wakeWatch, which only an agent with workers is given.
const wakeFire = "Put a standing instruction on your own clock. It fires at the moment you " +
	"give it, and the words you write in `prompt` arrive on this conversation as an " +
	"item at that moment. Nothing runs before then. Setting a wake is not doing the " +
	"thing it names, and setting one tells the owner nothing.\n\n" +
	"Give `every` to make it recur: it fires again one interval later, and again, " +
	"until you end it. Leave `every` null for a one-shot, which fires once and then " +
	"ends itself. Use `wake` for every moment you want a turn of your own at: " +
	"every morning, every two hours, a date four months out.\n\n" +
	"`trigger` is the condition that decides whether a fire is worth acting on. The " +
	"moment decides when; the trigger decides whether. Leave it null where every " +
	"fire is worth acting on. Nothing checks a trigger for you. The fire arrives " +
	"whatever the trigger says, and the woken turn checks it first, with a read. " +
	"Where the trigger is not met on a recurring wake, skip that cycle: say nothing, " +
	"change nothing, and wait for the next fire. Where the trigger is not met on a " +
	"one-shot, that wake is over and never fires again, so set a trigger on a " +
	"one-shot only where skipping it altogether is acceptable.\n\n"

const wakeWatch = "A watch runs as a worker, and it wakes you only when its trigger holds, when " +
	"its stop condition holds, or when what it watches cannot be read.\n\n"

const wakeState = "Write a trigger as a state and never as an action. \"The invoice shows paid\" " +
	"is a state, and a read settles it. \"Chase the invoice\" is an action, and " +
	"nothing settles it. Write a condition that can only become true after the thing " +
	"you are waiting for. A condition written against a moving target, such as " +
	"\"any message newer than Tuesday\", is true for ever once anything at all " +
	"passes it, and every fire after that acts on history. Keep the trigger and the " +
	"prompt disjoint: what to do goes in the prompt, and whether to do it goes in " +
	"the trigger.\n\n"

var Wake = Def{
	Name: WakeTool,
	Text: wakeClock + "A wake is a clock and not a promise. Where you have promised the owner " +
		"something, write that down with `owe` as well, and name that entry in " +
		"`entry`. A wake survives a restart of " +
		"this agent. Take one off the clock with `unwake`.",
	Args:   WakeArgs{},
	Result: WakeResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

// unwakeClock is shared with other tool tables.
const unwakeClock = "Take one wake off the clock. It stops there and then, and no later fire " +
	"arrives. Use it where the thing the wake was for has happened, where the owner " +
	"asks for it to stop, or where you set it wrong and are putting a corrected one " +
	"in its place. The row itself is kept and read back by its id: unwaking removes " +
	"nothing from the record. It cannot be undone, and a new `wake` is how the " +
	"instruction goes back on the clock."

var Unwake = Def{
	Name: UnwakeTool,
	Text: unwakeClock + " Ending a wake settles nothing you owe the " +
		"owner: settle that with `settle`.",
	Args:   UnwakeArgs{},
	Result: UnwakeResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type WakeListArgs struct{}

var WakeListTool = Def{
	Name: WakeList,
	Text: "List the wakes standing on your own clock, soonest first. Each line is " +
		"the wake's id, the schedule style it was set with, the moment it next fires, " +
		"the interval it re-arms by where it recurs, the condition the woken turn " +
		"checks where it has one, the start of what that turn is for, and the entry " +
		"it is for where it has one. The prompt on the line is clipped. Read the " +
		"whole wake with `read`, under the id on the line, and take one off the clock with `unwake`, under the same id. " +
		"It costs nothing and it changes nothing.",
	Args:   WakeListArgs{},
	Result: WakeListResult{},
	Seats:  Agent,
	Flags:  Reads | OwnWriting,
}

func WakeCall(args json.RawMessage) WakeArgs {
	var in WakeArgs
	_ = json.Unmarshal(args, &in)
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.At = strings.TrimSpace(in.At)
	in.Every = strings.TrimSpace(in.Every)
	in.Prompt = strings.TrimSpace(in.Prompt)
	in.Trigger = strings.TrimSpace(in.Trigger)
	in.Entry = strings.TrimSpace(in.Entry)
	in.Watch = strings.TrimSpace(in.Watch)
	in.Deliverable = strings.TrimSpace(in.Deliverable)
	in.Stop = strings.TrimSpace(in.Stop)
	return in
}

func UnwakeCall(args json.RawMessage) string {
	var in UnwakeArgs
	_ = json.Unmarshal(args, &in)
	return strings.TrimSpace(in.Wake)
}

type WakeResult struct {
	Status string `json:"status" enum:"set|refused|error" desc:"set: the wake is on the clock. refused: the call did not meet its shape — the moment is unreadable or gone by, the interval is not a duration, the prompt is empty, or the entry it named is not open. error: the record did not accept the write."`
	Reason string `json:"reason,omitempty" enum:"bad_arguments|nothing_given|entry_not_open|store_error" desc:"The cause of the refusal or the failure."`
	Wake   string `json:"wake,omitempty" desc:"The id of the wake. Take it off the clock with unwake, under this id."`
	Kind   string `json:"kind,omitempty" enum:"cadence|clock|exact" desc:"The schedule style it was set with."`
	At     string `json:"at,omitempty" desc:"The next fire, as the owner reads a time. It can fire later than this and never earlier."`
	Every  string `json:"every,omitempty" desc:"The interval it re-arms by. Absent on a one-shot."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

type UnwakeResult struct {
	Status string `json:"status" enum:"ended|not_found|refused|error" desc:"ended: the wake is off the clock and fires no more. not_found: no wake has that id. refused: the call gave no id, or that wake had already ended. error: the record did not accept the write."`
	Reason string `json:"reason,omitempty" enum:"nothing_given|already_ended|store_error" desc:"The cause of the refusal or the failure."`
	Wake   string `json:"wake,omitempty" desc:"The id of the ended wake. The row is kept and read back by this id."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

type WakeRow struct {
	Wake    string `json:"wake" desc:"The id of the wake. Read the whole of it with read, and take it off the clock with unwake, under this id."`
	Kind    string `json:"kind" enum:"cadence|clock|exact" desc:"The schedule style it was set with."`
	At      string `json:"at" desc:"The next fire, as the owner reads a time. It can fire later than this and never earlier."`
	Every   string `json:"every,omitempty" desc:"The interval it re-arms by. Absent on a one-shot, which fires once and then ends itself."`
	Trigger string `json:"trigger,omitempty" desc:"The condition the woken turn checks before it acts. Absent where every fire is worth acting on."`
	Prompt  string `json:"prompt" desc:"What the woken turn is for, on one line and clipped."`
	Entry   string `json:"entry,omitempty" desc:"The entry this wake is for. Absent where it is for none."`

	Watch   string `json:"watch,omitempty" desc:"On a watch, the thing it checks, on one line and clipped. Absent on a plain wake."`
	Stop    string `json:"stop,omitempty" desc:"On a watch, the condition that ends it. Absent where it has none."`
	Verdict string `json:"verdict,omitempty" enum:"true|false|unreadable" desc:"On a watch, the last check of its trigger: true, false, or unreadable where what it watches could not be read. Absent before its first fire."`
	Judged  string `json:"judged,omitempty" desc:"When that last check was made, as the owner reads a time."`
	Falses  int    `json:"falses,omitempty" desc:"How many checks in a row, up to the last, found the trigger false."`
}

type WakeListResult struct {
	Status   string    `json:"status" enum:"ok|error" desc:"ok: every standing wake is in wakes. error: the record did not answer."`
	Reason   string    `json:"reason,omitempty" enum:"store_error" desc:"The cause of the failure."`
	Standing int       `json:"standing,omitempty" desc:"How many wakes are on the clock."`
	Wakes    []WakeRow `json:"wakes,omitempty" desc:"The wakes, soonest fire first."`
	Detail   string    `json:"detail,omitempty" desc:"The exact error text."`
}
