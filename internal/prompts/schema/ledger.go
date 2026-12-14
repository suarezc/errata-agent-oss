package schema

import (
	"encoding/json"
	"strings"
)

const (
	OweTool    = "owe"
	SettleTool = "settle"

	LedgerList = "ledger_list"
)

const oweEntryNote = "The id of an open entry to rewrite in place, as " +
	"`ledger_list` names it — where it stands now, whose move is next, what it " +
	"is waiting on. Null writes a new one down."

const settleEntryNote = "The entry being settled, by the id `ledger_list` gives it."

type OweArgs struct {
	Entry       string   `json:"entry" null:"" desc:"which entry to rewrite"`
	Title       string   `json:"title" desc:"The outcome, stated as done-when: \"Tell the owner the moment export controls exist\". Not the subject and not the work — the thing whose arrival settles this."`
	Description string   `json:"description" desc:"Everything a stranger inheriting this at 3am needs in order to act on it without asking the owner again: the promise, the exact moment it was made, their own words, and the nuance that stops the next reader getting it wrong — \"he declined filing feedback twice, do not re-offer\". Nothing on the clock goes in it: a moment to act at is a wake, not an entry."`
	Status      string   `json:"status" enum:"pending|in_progress" null:"" desc:"Where it stands while it is open. Null is pending."`
	Holder      string   `json:"holder" enum:"you|owner" desc:"Whose move is next. you: yours, or a worker's or a wake's that you set for it. owner: it moves when the owner answers or acts."`
	BlockedBy   []string `json:"blocked_by" null:"" desc:"The ids of the entries this one is waiting on. Null where nothing is holding it up."`
	Anchor      string   `json:"anchor" null:"" desc:"The id of the message or event the promise was made in, exactly as the record gave it: the proof, for whoever reads this back. Null where there is none."`
}

type SettleArgs struct {
	Entry   string `json:"entry" desc:"which entry to settle"`
	Outcome string `json:"outcome" enum:"completed|deleted" desc:"completed: the outcome the title states has happened. deleted: it is withdrawn — the owner said never mind, or it should never have been written."`
	How     string `json:"how" desc:"One line: what settled it. \"Told him, release 4.2.\" \"The owner said never mind.\""`
}

var Owe = Def{
	Name: OweTool,
	Text: "Write down something you owe the owner, so that it outlives this " +
		"conversation. Write down a promise you made, a thing you said you will watch " +
		"for, or work you are carrying for them. The title is the outcome, stated as " +
		"done-when. The description is everything a stranger inheriting it needs, in " +
		"order to act on it without asking them again. Call it with an entry's id to " +
		"rewrite " +
		"that one in place rather than write a second. A rewrite replaces the fields " +
		"you give, and what they said before is kept nowhere. It refuses an entry that " +
		"is already closed, and a closed entry cannot be reopened. An entry stays " +
		"open until you settle it, and `ledger_list` reads the open ones. Nothing " +
		"retires it by itself, and nothing reminds the owner of it. Writing an entry " +
		"down is not doing the thing it names.",
	Args:   OweArgs{},
	Tune:   []Tune{Desc("entry", oweEntryNote)},
	Result: OweResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

var Settle = Def{
	Name: SettleTool,
	Text: "Close one entry of the ledger: the outcome has happened, or it is " +
		"withdrawn. Settle it only where the outcome the title states has actually " +
		"happened, because nothing here checks that it did. The line you settle it " +
		"with is kept with it. It cannot be undone: a settled entry cannot be " +
		"reopened, and no call here moves it back. The row itself is kept and read " +
		"back by id with `read`, and withdrawing an entry sets its status " +
		"rather than removing anything.",
	Args:   SettleArgs{},
	Tune:   []Tune{Desc("entry", settleEntryNote)},
	Result: SettleResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type LedgerListArgs struct{}

var LedgerListTool = Def{
	Name: LedgerList,
	Text: "List every entry of the ledger that is still open: what you owe the " +
		"owner as it stands. The entries whose next move is the owner's come " +
		"first; the rest follow in the order they were written. Each line is the " +
		"entry's id, where it stands, whose move is next, the task it was written in " +
		"where it names one, and the start of the outcome, with the wakes and workers " +
		"set for it under it. The outcome on the line is clipped. Read the whole " +
		"entry — the promise, the moment it was made, the owner's own words, and what " +
		"the next reader has to be careful of — with `read`, under the id on " +
		"the line. Rewrite one with `owe` and close one with `settle`, under the same " +
		"id. It costs nothing and it changes nothing.",
	Args:   LedgerListArgs{},
	Result: LedgerListResult{},
	Seats:  Agent,
	Flags:  Reads | OwnWriting,
}

func OweCall(args json.RawMessage) OweArgs {
	var in OweArgs
	_ = json.Unmarshal(args, &in)
	in.Entry = strings.TrimSpace(in.Entry)
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Status = strings.TrimSpace(in.Status)
	in.Holder = strings.ToLower(strings.TrimSpace(in.Holder))
	in.Anchor = strings.TrimSpace(in.Anchor)
	return in
}

func SettleCall(args json.RawMessage) SettleArgs {
	var in SettleArgs
	_ = json.Unmarshal(args, &in)
	return SettleArgs{
		Entry:   strings.TrimSpace(in.Entry),
		Outcome: strings.TrimSpace(in.Outcome),
		How:     strings.TrimSpace(in.How),
	}
}

type OweResult struct {
	Status  string   `json:"status" enum:"opened|rewritten|not_found|error" desc:"opened: the tool wrote a new entry. rewritten: the named entry now holds this text; the old text is not kept. not_found: no entry has that id. error: the record did not accept the write."`
	Entry   string   `json:"entry,omitempty" desc:"The id of the entry. The entry stays on your open list until you settle it."`
	Changed []string `json:"changed,omitempty" desc:"The names of the fields the rewrite changed."`
	Detail  string   `json:"detail,omitempty" desc:"The exact error text."`
}

type SettleResult struct {
	Status  string   `json:"status" enum:"settled|not_found|refused|error" desc:"settled: the entry is closed and kept. not_found: no entry has that id. refused: the call gave no entry id. error: the record did not accept the settle."`
	Reason  string   `json:"reason,omitempty" enum:"nothing_given" desc:"The cause of the refusal."`
	Entry   string   `json:"entry,omitempty" desc:"The id of the settled entry. Read it back with read. It cannot reopen."`
	Outcome string   `json:"outcome,omitempty" enum:"completed|deleted" desc:"How it was settled."`
	How     string   `json:"how,omitempty" desc:"The settle text, kept with the entry."`
	Wakes   []string `json:"wakes,omitempty" desc:"The wakes set for this entry that are still on the clock. Each fires at its moment until you unwake it."`
	Detail  string   `json:"detail,omitempty" desc:"The exact error text."`
}

type LedgerRow struct {
	Entry   string      `json:"entry" desc:"The id of the entry. Read the whole of it with read, under this id."`
	Status  string      `json:"status" enum:"pending|in_progress" desc:"Where it stands."`
	Holder  string      `json:"holder" enum:"you|owner" desc:"Whose move is next."`
	Task    string      `json:"task,omitempty" desc:"The task the entry was written in, where it names one."`
	Title   string      `json:"title" desc:"The outcome, on one line and clipped."`
	Wakes   []WakeRow   `json:"wakes,omitempty" desc:"The wakes set for this entry that are on the clock, soonest first."`
	Workers []WorkerRow `json:"workers,omitempty" desc:"The workers spawned for this entry that are running or parked."`
}

type LedgerListResult struct {
	Status  string      `json:"status" enum:"ok|error" desc:"ok: every open entry is in entries. error: the record did not answer."`
	Reason  string      `json:"reason,omitempty" enum:"store_error" desc:"The cause of the failure."`
	Open    int         `json:"open,omitempty" desc:"How many entries are open."`
	Entries []LedgerRow `json:"entries,omitempty" desc:"The open entries, the owner's first."`
	Detail  string      `json:"detail,omitempty" desc:"The exact error text."`
}
