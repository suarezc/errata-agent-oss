package schema

const Open = "open"

type OpenArgs struct {
	URL string `json:"url" desc:"The address of a public page, http or https."`
}

// openFetch is shared with other tool tables.
const openFetch = "It is one plain request with no account and no " +
	"cookies, on every hop of a redirect. It never reaches a page behind a " +
	"sign-in or a paywall. It never runs scripts. A page that draws itself with " +
	"scripts comes back as whatever markup the server sent. Where that is almost " +
	"nothing, the answer says so. Where it is boilerplate, the answer reads like " +
	"content and is not. A block or a human check is found by the words on the " +
	"page, so a check worded another way reads as an ordinary page. It reads the " +
	"page once, at this moment. It does not prove that a price, a seat or a room " +
	"is still there when you state it. A page it cannot read as text answers with " +
	"what came back instead of one."

var OpenTool = Def{
	Name: Open,
	Text: "Open one public page at an address you already have, and read it as " +
		"text. You are given the start of the text, the size and an id. The whole page " +
		"is stored as a source of this task, under the id. Read all of it with `read`. " +
		"To find one part of a long page, search for that part with `search_record`. " +
		"A hit from this page comes back under the same id. Set `task` to this task's " +
		"id to search only this task's pages. " + openFetch + " A page that needs an account, a form or a press is a worker's, " +
		"through `browser_open`. It answers in about a second and costs nothing.",
	Args:   OpenArgs{},
	Result: OpenResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | Trails,
}

type OpenResult struct {
	Status   string `json:"status" enum:"ok|cut|refused|error" desc:"ok: the whole page is in text. cut: text holds the start; the artifact holds the whole page. refused: this tool does not read that address or that page. error: the site did not answer."`
	Reason   string `json:"reason,omitempty" enum:"nothing_given|not_public_web|no_site_named|not_text|empty_answer|too_large|provider_error" desc:"not_public_web: the address is not http or https. no_site_named: the address names no site. not_text: the answer is not text — an image, a file, or a PDF that could not be read. empty_answer: the page has no words. It is a bot check, a sign-in, a script-drawn page, a PDF with no text layer, or empty. too_large: the answer is a PDF over the four-megabyte read limit, and it was not read."`
	URL      string `json:"url,omitempty" desc:"The final address after redirects. The tool read this address."`
	Asked    string `json:"asked,omitempty" desc:"The requested address, when it differs from url."`
	Kind     string `json:"kind,omitempty" desc:"What came back: text, html, pdf, blocked, signin, script, error."`
	HTTP     int    `json:"http,omitempty" desc:"The HTTP status code from the site."`
	Artifact string `json:"artifact,omitempty" desc:"The id of the whole stored page. Read all of it with read, under this id. A search_record hit from this page has this id."`
	Title    string `json:"title,omitempty" desc:"The page title."`
	Pages    int    `json:"pages,omitempty" desc:"The number of pages in a PDF."`
	Chars    int    `json:"chars,omitempty" desc:"The number of characters in the whole page."`
	Shown    int    `json:"shown,omitempty" desc:"The number of characters in text."`
	Text     string `json:"text,omitempty" desc:"The page as text."`
	Capped   bool   `json:"capped,omitempty" desc:"True when the page was longer than the four-megabyte read limit. The stored page is the first four megabytes."`
	Detail   string `json:"detail,omitempty" desc:"The exact text from the site: its refusal message, or the network error."`
}
