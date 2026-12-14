package schema

import (
	"errata-agent/internal/model"
)

const (
	BrowserOpenTool = "browser_open"
)

type BrowserOpenArgs struct {
	URL string `json:"url" desc:"The address to open, in full. It is opened in a real browser — signed in as the agent, on its own profile — and what comes back is the page as it renders."`
	Why string `json:"why" desc:"What this page is for, in a line: what you could not get without a browser. It goes on the record beside the access this takes."`
}

var BrowserOpen = Def{
	Name: BrowserOpenTool,
	Text: "Open one address in a real browser, and act on the page it renders. The browser is for doing and not for reading. Use it to sign " +
		"in, to fill something in, to press something, to choose something, or to pay. " +
		"Read a page with `open`. Use a browser to read only where `open` on that host " +
		"came back walled or as a script-only shell. Live, current, availability and " +
		"to-be-sure are not reasons. The other paths are the search results themselves " +
		"and the vendor's own page: a hostel's site, an airline's, a shop's. An " +
		"aggregator that renders nothing to `open` is a reason to go to the vendor's " +
		"page, and never a reason for a browser. A published rate, labelled as not a " +
		"live quote, answers a research ask. Doing is what changes something in the " +
		"owner's world: an account signed into, a booking made, a form that submits " +
		"their details, a payment. Filling a search box, a date picker or a filter, " +
		"only to see what the page then shows, is reading. Do that reading with " +
		"`open`, with the search results, or on the vendor's page. The browser runs on " +
		"one stored profile. " +
		"Its cookies and its sign-ins are whatever earlier work left there, and they " +
		"stay after this worker ends. It opens on the tabs an earlier worker left " +
		"where one " +
		"is still warm, so read the tab line before you act. It does not detect a " +
		"wall: a captcha or a block comes back as ordinary page text for you to read. " +
		"It costs money for as long as it is held, including while it waits on the " +
		"owner. The browser stays with you until this worker ends.",
	Args: BrowserOpenArgs{},

	Seats: Worker,
}

func BrowserOpenDef() model.ToolDef { return BrowserOpen.ToolDef() }
