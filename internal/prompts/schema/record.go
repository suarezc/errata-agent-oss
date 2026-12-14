package schema

const SearchRecord = "search_record"

const (
	ScopeWork         = "work"
	ScopeConversation = "conversation"
)

type SearchRecordArgs struct {
	Query string `json:"query" null:"" desc:"What you are looking for, in any words. With order set, null lists every hit the other arguments keep."`
	Task  string `json:"task" null:"" desc:"A task id. Keep only hits from that task. Null is every task."`
	Scope string `json:"scope" null:"" enum:"work|conversation" desc:"conversation: only the messages between the owner and this agent, the questions this agent asked, and the answers. work: only the rest: steps, documents, pages, day and week summaries, and facts. Null is both."`
	Since string `json:"since" null:"" desc:"Keep only hits written at or after this time, as 2026-09-04 or a full RFC 3339 time. A date is the start of that day in the owner's time zone. Null has no start."`
	Until string `json:"until" null:"" desc:"Keep only hits written at or before this time, same shape. A date is the end of that day. Null has no end."`
	Order string `json:"order" null:"" enum:"oldest|newest" desc:"oldest: the hits in the order they were written, the oldest first. newest: the same hits, the newest first. With a query, the hits are the ones that hold a word of the query. Null puts the best match first."`
	Page  int    `json:"page" null:"" desc:"Which ten hits to show: 1 is the first ten, 2 the next ten, and so on. Null is 1."`
}

// recordQuery, recordRank and recordAge are shared with other tool tables.
const (
	recordQuery = "Put what you are looking for in `query`, in any words: an id, a name, " +
		"a number, a quoted phrase, or the idea in your own words. Each hit is matched on " +
		"its words and its meaning together, so you do not need the record's exact words. " +
		"A search word also matches a word in the record that starts with it. There is no " +
		"stemming: \"bagel\" finds bagels, and \"bagels\" does not find bagel. The word " +
		"match skips common words such as \"the\", \"of\" and \"under\", unless the query " +
		"holds nothing else.\n"
	recordRank = "The best match comes first. Of hits that match about " +
		"as well, the newer comes first. Two hits that disagree both come back, each with " +
		"its time. The search does not decide between them, and you must.\n"
	recordAge = "A record states what was said " +
		"or read at the time. It does not prove that this is still true. A read time on a " +
		"hit is when that page was read."
)

var SearchRecordTool = Def{
	Name: SearchRecord,
	Text: "Search what this agent knows, what was said, and what its work found, across " +
		"every task. " + recordQuery +
		"The answer starts with `subjects`: at most three memory files that match best. A " +
		"memory file is a standing document, the owner's own document, or a preference " +
		"file. Memory files are never among the hits.\n" +
		"Set `scope` to `conversation` to keep only the messages between the owner and this " +
		"agent. Set it to `work` to keep only what the work produced. Set `task` to a task " +
		"id to keep only the hits from that task. `since` and `until` keep only hits from " +
		"that time.\n" +
		"Set `order` to `oldest` or `newest` to get the hits in the order they were written, " +
		"for example the first message of the conversation or the last day's work. With " +
		"`order` set and no query, every hit that `scope`, `task`, `since` and `until` keep " +
		"comes back.\n" +
		"Each hit is a short passage around the match, not the whole of what it came from. " +
		"Read the whole with `read`, under the hit's id. A saved page is found here by its " +
		"title and address, not by its text. To find words inside a page that was read, " +
		"use `search_transcripts`. Read a page's whole text with `read` under its id, " +
		"or live with `open`. " + recordRank + recordAge + " Where the record is empty about the owner's own " +
		"life, read the live source before you tell them there is none: their mail, their " +
		"calendar, or the page itself.\n" +
		"It shows ten hits at a time, and `page` shows the next ten. It costs nothing and it " +
		"changes nothing.",
	Args:   SearchRecordArgs{},
	Result: SearchRecordResult{},

	Seats: Agent | Worker,
	Flags: Reads | OwnWriting,
}

type RecordSubject struct {
	ID      string `json:"id" desc:"The id of the memory file. Read the whole with read, under this id."`
	Title   string `json:"title" desc:"The title of the memory file."`
	Passage string `json:"passage" desc:"The text around the match, not the whole file."`
}

type RecordHit struct {
	ID      string `json:"id" desc:"The id of the source. Read the whole with read, under this id."`
	Kind    string `json:"kind" desc:"The kind of the source. owner: a message from the owner. agent: a message from this agent. question: a question this agent asked, with the owner's answer. answer: an answer this agent wrote, with no record that it was sent. A sent answer comes back as an agent hit, in the words the owner saw. step: what a step reported. document: what the work wrote or read. rollup: a day or week summary. fact: a line of the facts about the owner."`
	Task    string `json:"task,omitempty" desc:"The task id, when the source belongs to a task."`
	Title   string `json:"title" desc:"The title of the source."`
	At      string `json:"at" desc:"When the source was written."`
	Read    string `json:"read,omitempty" desc:"The time the source page was read, when there is one."`
	URL     string `json:"url,omitempty" desc:"The address the source page was read from, when there is one."`
	Passage string `json:"passage" desc:"A short part of the source: the text around the match, or the start of the source when the call gave no query."`
}

type SearchRecordResult struct {
	Status   string          `json:"status" enum:"ok|cut|refused|error" desc:"ok: this page holds the last of the hits. cut: more hits follow on the next page. refused: the call gave no search words and no order, a page below 1, an order other than oldest or newest, or a time that is not a date or a full time. error: the search failed."`
	Reason   string          `json:"reason,omitempty" enum:"nothing_given|bad_arguments|store_error" desc:"The cause of the refusal or the failure."`
	Subjects []RecordSubject `json:"subjects,omitempty" desc:"At most three memory files that match the query, the best match first."`
	Found    int             `json:"found,omitempty" desc:"The number of hits on every page together."`
	Shown    int             `json:"shown,omitempty" desc:"The number of hits on this page."`
	Hits     []RecordHit     `json:"hits,omitempty" desc:"The hits on this page: the best match first, or in time order when the call set order."`
	Detail   string          `json:"detail,omitempty" desc:"The exact error text."`
}
