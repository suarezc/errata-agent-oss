package schema

const (
	Read = "read"

	Web = "web"

	StandingList = "standing_list"
)

type ReadArgs struct {
	ID string `json:"id" desc:"The id of what to read, exactly as a tool gave it."`
}

type WebArgs struct {
	Query string `json:"query" desc:"What to search the public web for."`
}

var ReadTool = Def{
	Name: Read,
	Text: "Read one thing the record holds, whole, by its id. It reads every id that " +
		"`search_record` and `standing_list` give: a document, a step, a message, a " +
		"standing document, a preference file, and the owner's own document, whose id " +
		"is owner. It also reads a ledger entry, a task and a wake.\n" +
		"A document is what the work wrote, or a page as it was read. It is the text as " +
		"it was stored. It does not prove that the page still says the same thing. Read " +
		"the page again with `open` before you state a price or a time.\n" +
		"A step is what the step was asked to do and what it reported. A message is one " +
		"message between the owner and this agent, with who sent it and when.\n" +
		"A standing document is what the owner wrote about a subject and what this agent " +
		"knows about it now. A claim in its notes cites the document it rests on. A " +
		"preference file is one subject of how the owner wants things done: their own " +
		"words, when they said them, and each rule with the scene it came from. The " +
		"one-pager lists each preference file under its id. The notes and the summaries " +
		"are this agent's own writing from earlier work. They are as current as the last " +
		"work on that subject. A note that a place, a price or a booking stood does not " +
		"prove that it stands now.\n" +
		"A ledger entry is one thing you owe the owner, as it stands, with the ids of the " +
		"open entries that wait on it. A settled entry comes back as it stood when it was " +
		"settled. A task is its goal and its steps, with what each step reported. A wake " +
		"is the moment it next fires, the words the woken turn is given, and the " +
		"condition that turn checks first.\n" +
		"An id the record does not hold answers not_found. It costs nothing and it " +
		"changes nothing.",
	Args:   ReadArgs{},
	Result: ReadResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | OwnWriting,
}

type ReadResult struct {
	Status string `json:"status" enum:"ok|not_found|refused|error" desc:"ok: the whole of it is in text. not_found: the record holds nothing under that id. refused: the call gave no id. error: the record failed to answer."`
	Reason string `json:"reason,omitempty" enum:"nothing_given|store_error" desc:"The cause of the refusal or the failure."`
	ID     string `json:"id,omitempty" desc:"The current id on the record. An old id resolves to this one."`
	Kind   string `json:"kind,omitempty" enum:"document|step|message|standing|preference|entry|task|wake" desc:"What the id named. document: what the work wrote or read. step: one step of a task, with its latest screenshots. message: one message between the owner and this agent. standing: a standing document or the owner's own document. preference: a preference file. entry: a ledger entry. task: a task with its steps. wake: a wake."`
	Title  string `json:"title,omitempty" desc:"The title, where it has one."`
	URL    string `json:"url,omitempty" desc:"The address the page was read from, on a document that was read from one."`
	Text   string `json:"text,omitempty" desc:"The whole text, exactly as stored."`

	Blocks []string `json:"blocks,omitempty" desc:"On a ledger entry: the ids of the open entries that wait on this one."`
	Detail string   `json:"detail,omitempty" desc:"The exact error text."`
}

var WebTool = Def{
	Name: Web,
	Text: "Search the public web for a page you do not already have an address " +
		"for. The results come from a search index. It answers with up to eight " +
		"results. Each result has `url`, `site`, `title`, `excerpt`, and `published` " +
		"when the index knew the page's date. The excerpt is text the index took " +
		"from the page. It is not the page, and it does not prove what the page " +
		"says now. Read a price, a date or an availability off the page itself " +
		"with `open`, and treat a figure in an excerpt as a floor. A result without " +
		"`published` is undated. The `url` is the address you cite: when the source " +
		"matters to the owner, send it as a link. An empty answer proves that this " +
		"search found nothing. It does not prove that nothing exists. If what you " +
		"need is already in front of you or on the record, use `search_record` " +
		"instead. One call takes about a second, and every call costs money.",
	Args:   WebArgs{},
	Result: WebSearchResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | Trails,
}

type StandingListArgs struct{}

var StandingListTool = Def{
	Name: StandingList,
	Text: "List the standing documents: the subjects this agent and its owner know " +
		"something about. The list holds every active subject, and then the subjects " +
		"completed most recently, up to 30 lines. Every active subject is on the list, " +
		"even when there are more than 30. Each line is the document's id, its title, " +
		"its kind, its type, its status, and when it was last written. A completed " +
		"subject that is not on the list is still found by `search_record` and read " +
		"by its id. Read the whole of one — the notes as they stand, and the " +
		"artifacts those notes were written off — with `read`, " +
		"under the id on the line. It costs nothing and it changes nothing.",
	Args:   StandingListArgs{},
	Result: StandingListResult{},

	Seats: Agent,
	Flags: Reads | OwnWriting,
}

type WebHit struct {
	URL       string `json:"url" desc:"The page address. Cite this address."`
	Site      string `json:"site" desc:"The site it is on."`
	Title     string `json:"title" desc:"The page title."`
	Published string `json:"published,omitempty" desc:"The date the index reports for the page. Missing means the index did not know it."`
	Excerpt   string `json:"excerpt" desc:"An excerpt of the page taken by the search index. It is not the whole page."`
}

type WebSearchResult struct {
	Status  string   `json:"status" enum:"ok|refused|error" desc:"ok: the results are in results. refused: the call gave no query, or this server has no web search. error: the search failed."`
	Reason  string   `json:"reason,omitempty" enum:"nothing_given|web_offline|provider_error" desc:"The cause of the refusal or the failure."`
	Query   string   `json:"query,omitempty" desc:"The query as it was searched for."`
	Results []WebHit `json:"results,omitempty" desc:"Up to eight results, best match first."`
	Text    string   `json:"text,omitempty" desc:"A note on results the index sent that could not be listed."`
	Detail  string   `json:"detail,omitempty" desc:"The exact error text from the search."`
}

type StandingRow struct {
	Document string `json:"document" desc:"The id of the document. Read the whole of it with read, under this id."`
	Title    string `json:"title" desc:"What the subject is, in a few words."`
	Kind     string `json:"kind" enum:"person|organization|project|workstream|fact" desc:"What sort of subject it is."`
	Type     string `json:"type,omitempty" desc:"The subject's own word for what it is, such as trip or search."`
	Status   string `json:"status" enum:"active|completed" desc:"active: the work on the subject goes on. completed: the record shows that the work ended."`
	Updated  string `json:"updated" desc:"When the document was last written, as the owner reads a time."`
}

type StandingListResult struct {
	Status    string        `json:"status" enum:"ok|error" desc:"ok: the list is in documents. error: the record did not answer."`
	Reason    string        `json:"reason,omitempty" enum:"store_error" desc:"The cause of the failure."`
	Held      int           `json:"held,omitempty" desc:"How many standing documents there are, on the list or not."`
	Documents []StandingRow `json:"documents,omitempty" desc:"Every active document, most recently written first, then the documents completed most recently."`
	Detail    string        `json:"detail,omitempty" desc:"The exact error text."`
}
