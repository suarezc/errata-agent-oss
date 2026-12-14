package schema

const SearchTranscripts = "search_transcripts"

type SearchTranscriptsArgs struct {
	Query  string `json:"query" desc:"The words to look for."`
	TaskID string `json:"task_id" null:"" desc:"The id of one task, to search only the runs and the pages that belong to it. Null searches every task."`
	StepID string `json:"step_id" null:"" desc:"The id of one step, to search only that step's own run and the pages it saved. Null searches every step."`
	Limit  int    `json:"limit" null:"" desc:"How many lines and how many pages to show, at most twenty-five each. Null shows ten of each."`
}

var SearchTranscriptsTool = Def{
	Name: SearchTranscripts,
	Text: "Search the transcripts and the full text of the pages this agent has " +
		"read. A transcript is one run as it happened, line by line: every reply " +
		"the model gave, every tool call with its arguments and its answer, and " +
		"every browser action. Search it when you need what a run did, rather " +
		"than what was written down afterwards, or where a step stopped. A saved " +
		"page is not searched by its text in `search_record`, which only holds " +
		"its title and address; its whole text is searched here instead, with no " +
		"cut for length. Search the record first with `search_record`. The " +
		"record is shorter and it is what this agent chose to keep. Come here " +
		"when the record does not hold it, or to find a word inside a page past " +
		"its title and address. Give `task_id` to search one task, or `step_id` " +
		"to search one step: this keeps only the runs that belong to it and the " +
		"pages it saved. Leave both out to search every run and every page. Each " +
		"transcript hit names the task, the step and the line's number in that " +
		"step, and shows that line's text; a long line is cut there, so the hit " +
		"shows where the thing was said and the log beside it holds the whole of " +
		"it. Each page hit names the page's id, its title, its address, when it " +
		"was read, and the task and step that saved it, beside the text around " +
		"the match; read the whole of the page with `read`, under this id. No " +
		"tool opens a whole transcript. A transcript or a page says what " +
		"happened at the time. It does not prove that this is still true. It " +
		"costs nothing and it changes nothing. Lines and pages each come back " +
		"best match first, in their own list. The best match is the line or the " +
		"page most about your words, not the first one that carries them. " +
		"Matching is on the words themselves. A line or a page that says the " +
		"same thing in other words does not come back. An empty answer proves " +
		"only that these words are on no line and in no page. It shows ten lines " +
		"and ten pages unless you ask for more, and it says how many of each it " +
		"did not show.",
	Args:   SearchTranscriptsArgs{},
	Result: SearchTranscriptsResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | OwnWriting,
}

type TranscriptLine struct {
	Task string `json:"task,omitempty" desc:"The task the run belongs to."`
	Step string `json:"step,omitempty" desc:"The step this line belongs to."`
	Log  string `json:"log,omitempty" desc:"The log file, for a line that belongs to no step."`
	N    int    `json:"n" desc:"The line's number in that run."`
	Kind string `json:"kind" desc:"What the line was: a reply, a tool call, a browser action."`
	Seat string `json:"role,omitempty" desc:"Whose line it was."`
	Tool string `json:"tool,omitempty" desc:"The tool or browser action, when the line names one."`
	At   string `json:"at" desc:"The time of the line."`
	Text string `json:"text" desc:"The text around the matched words. A long line is cut here and whole in the log."`
}

type PageHit struct {
	ID    string `json:"id" desc:"The id of the saved page. Read the whole of it with read, under this id."`
	Title string `json:"title" desc:"The page's title."`
	URL   string `json:"url,omitempty" desc:"The address the page was read from, when it was read from one."`
	Read  string `json:"read,omitempty" desc:"When the page was read."`
	Task  string `json:"task,omitempty" desc:"The task that saved the page."`
	Step  string `json:"step,omitempty" desc:"The step that saved the page."`
	Text  string `json:"text" desc:"The text around the matched words, not the whole page."`
}

type SearchTranscriptsResult struct {
	Status     string           `json:"status" enum:"ok|cut|refused|error" desc:"ok: every matching line and page is in lines and pages. cut: the best of each is shown; more matched. refused: the call gave no search words. error: the search failed."`
	Reason     string           `json:"reason,omitempty" enum:"nothing_given|store_error" desc:"The cause of the refusal or the failure."`
	Task       string           `json:"task,omitempty" desc:"The task the search was limited to, when the call named one."`
	Step       string           `json:"step,omitempty" desc:"The step the search was limited to, when the call named one."`
	Found      int              `json:"found,omitempty" desc:"The number of lines that matched."`
	Shown      int              `json:"shown,omitempty" desc:"The number of lines included."`
	Lines      []TranscriptLine `json:"lines,omitempty" desc:"The lines, best match first."`
	PagesFound int              `json:"pages_found,omitempty" desc:"The number of pages that matched."`
	PagesShown int              `json:"pages_shown,omitempty" desc:"The number of pages included."`
	Pages      []PageHit        `json:"pages,omitempty" desc:"The pages, best match first."`
	Detail     string           `json:"detail,omitempty" desc:"The exact error text."`
}
