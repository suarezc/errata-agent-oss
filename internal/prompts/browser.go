package prompts

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const SnapshotBudget = 0

const SnapshotImageFloor = 200

const BrowserReadCopy = "This browser runs on a copy of the stored browser profile, the " +
	"profile that holds the owner's sign-ins and cookies. The copy was made when this " +
	"browser opened, so it starts signed in wherever the profile was. Sign-ins and " +
	"cookies made in this browser are not kept after it closes.\n"

func BrowserOpening(liveView, home string, reattached, copy bool) string {
	var b strings.Builder
	b.WriteString("\n<browser>\n")
	switch {
	case reattached:
		b.WriteString("This is the same browser you were driving before, kept open while " +
			"the owner was asked. It is still on the page you left it on.\n")
	case strings.TrimSpace(home) != "":
		b.WriteString("The browser is open on your homepage. Every action answers with the " +
			"page as it is afterwards: the accessibility snapshot, with a ref on every " +
			"element.\n")
		fmt.Fprintf(&b, "<homepage>%s</homepage>\n", strings.TrimSpace(home))
	default:
		b.WriteString("The browser is open on a blank page. Every action answers with the " +
			"page as it is afterwards: the accessibility snapshot, with a ref on every " +
			"element.\n")
	}
	if copy {
		b.WriteString(BrowserReadCopy)
	}
	if liveView != "" {
		fmt.Fprintf(&b, "<live_view>%s</live_view>\n", liveView)
	}
	b.WriteString("</browser>\n")
	return b.String()
}

// BrowserHolder is a step that holds a browser, as a browserless worker's
// report names it. Since is already in the owner's time.
type BrowserHolder struct {
	Step, Title, Since string

	Copy bool
}

func writeHolders(b *strings.Builder, holders []BrowserHolder) {
	if len(holders) == 0 {
		b.WriteString("No step of this agent is listed as holding a browser.\n")
		return
	}
	b.WriteString("The browsers are held by:\n")
	for _, holder := range holders {
		what := "the writable browser, which runs on the stored profile itself and keeps " +
			"its sign-ins and cookies"
		if holder.Copy {
			what = "a read copy of the stored profile"
		}
		fmt.Fprintf(b, "- %s", holder.Step)
		if title := oneLine(holder.Title); title != "" {
			fmt.Fprintf(b, " (%s)", title)
		}
		fmt.Fprintf(b, ": %s, since %s\n", what, holder.Since)
	}
}

func seconds(d time.Duration) string {
	n := int(d.Round(time.Second).Seconds())
	if n <= 1 {
		return "1 second"
	}
	return strconv.Itoa(n) + " seconds"
}

// NoBrowserOpened is the result of a browser open that waited its bound for a
// browser and got none.
func NoBrowserOpened(waited time.Duration, holders []BrowserHolder) string {
	var b strings.Builder
	fmt.Fprintf(&b, "No browser came free in %s, so none opened.\n", seconds(waited))
	writeHolders(&b, holders)
	return b.String()
}

// WorkerNoBrowser is the report the harness writes for a worker it parked
// because no browser came free.
func WorkerNoBrowser(stepID string, waited time.Duration, misses int, holders []BrowserHolder) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Worker %s did not get a browser: none came free in %s. It is parked "+
		"without one.\n", stepID, seconds(waited))
	times := "times"
	if misses == 1 {
		times = "time"
	}
	fmt.Fprintf(&b, "The browser open has failed %d %s for this worker.\n", misses, times)
	writeHolders(&b, holders)
	b.WriteString("A steer to this worker tries the browser open again.\n")
	return b.String()
}

type TabState struct {
	Index int

	Count int

	Title, URL string

	Known bool
}

var tabEntry = regexp.MustCompile(`^- (\d+):\s*(\(current\)\s*)?(.*)$`)

const TabsBlock = "### Open tabs"

func ReadTabs(snapshot string) (TabState, string) {
	body, entries := cutTabs(snapshot)
	state := TabState{}
	for i, entry := range entries {
		title, address := splitTab(entry.what)
		if entry.current {
			state.Index, state.Title, state.URL, state.Known = i+1, title, address, true
		}
	}
	state.Count = len(entries)
	if state.Known {
		return state, body
	}

	state = TabState{Index: 1, Count: 1, Title: lineAfter(body, "- Page Title:"),
		URL: lineAfter(body, "- Page URL:")}
	state.Known = state.Title != "" || state.URL != ""
	if len(entries) > 0 {
		state.Count = len(entries)
	}
	return state, body
}

type tab struct {
	current bool
	what    string
}

func cutTabs(snapshot string) (string, []tab) {
	lines := strings.Split(snapshot, "\n")
	kept, entries := make([]string, 0, len(lines)), []tab{}
	inside := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == TabsBlock:
			inside = true
			continue
		case inside && strings.HasPrefix(trimmed, "###"):
			inside = false
		case inside:
			if found := tabEntry.FindStringSubmatch(trimmed); found != nil {
				entries = append(entries, tab{
					current: strings.TrimSpace(found[2]) != "",
					what:    strings.TrimSpace(found[3]),
				})
			}
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), entries
}

func splitTab(entry string) (title, address string) {
	if !strings.HasPrefix(entry, "[") || !strings.HasSuffix(entry, ")") {
		return entry, ""
	}
	at := strings.LastIndex(entry, "](")
	if at < 0 {
		return entry, ""
	}
	return entry[1:at], entry[at+2 : len(entry)-1]
}

func lineAfter(snapshot, key string) string {
	for _, line := range strings.Split(snapshot, "\n") {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), key); found {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func TabLine(now, before TabState) string {
	if !now.Known {
		return ""
	}
	title := strings.TrimSpace(oneLine(now.Title))
	if title == "" {
		title = "(untitled)"
	}
	line := fmt.Sprintf("Tab %d of %d: %s — %s", now.Index, now.Count, title, hostPath(now.URL))
	switch {
	case !before.Known || now.Index == before.Index:
		return line
	case now.Count > before.Count:
		return line + " (a new tab opened; you are on it now)"
	default:
		return line + " (you switched tabs)"
	}
}

func hostPath(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return "(no address)"
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return address
	}
	return parsed.Host + parsed.Path
}

type BrowserOutput struct {
	Tabs string

	Result string

	// ScreenshotID is the browser window's artifact, and PageID the whole
	// page's, empty when the browser did not capture it.
	ScreenshotID string
	PageID       string

	// Asked is true when the screenshot is the one the model's call took, and
	// View is what that call asked to capture.
	Asked bool
	View  string

	Snapshot string

	Cut SnapshotCut

	Compact PageFold

	Changes PageChanges

	SnapshotErr string
}

func BrowserActionOutput(in BrowserOutput) string {
	var b strings.Builder

	if tabs := strings.TrimSpace(in.Tabs); tabs != "" {
		b.WriteString(tabs)
		b.WriteString("\n")
	}
	result := strings.TrimSpace(in.Result)
	if result == "" {
		result = "ok"
	}
	b.WriteString(result)
	switch {
	case in.ScreenshotID != "" && in.Asked:
		fmt.Fprintf(&b, "\n\n[screenshot %s] — %s, the screenshot this call took, attached "+
			"below and stored as an artifact of this task.\n", in.ScreenshotID, ShotView(in.View))
	case in.ScreenshotID != "":
		b.WriteString("\n\n" + shotLines(in.ScreenshotID, in.PageID, "after this action",
			"taken automatically"))
	}

	if in.SnapshotErr != "" {
		fmt.Fprintf(&b, "\n\nThe page could not be read afterwards: %s\n", in.SnapshotErr)
	} else {

		if in.Changes.On {
			b.WriteString("\n<snapshot changes=\"yes\">\n")
			b.WriteString(in.Snapshot)
			b.WriteString("\n")
			b.WriteString(changesFooter(in.Changes))
			b.WriteString("</snapshot>\n")
			return b.String()
		}
		fmt.Fprintf(&b, "\n<snapshot cut=%q compact=%q>\n",
			yesNo(in.Cut.Cut()), yesNo(in.Compact.On))
		if strings.TrimSpace(in.Snapshot) == "" {
			b.WriteString("(this page has no accessibility snapshot at all)\n")
		} else {
			b.WriteString(in.Snapshot)
			b.WriteString("\n")
		}
		if in.Compact.On {
			fmt.Fprintf(&b, "%s of %s lines of the page are shown: what can be acted "+
				"on, what changed, and the text around where you are. Folded: %s, %s.\n",
				thousands(in.Compact.Shown), thousands(in.Compact.Of),
				pageBoxes(in.Compact.Containers), pageTexts(in.Compact.Text))
		}
		if in.Cut.Cut() {
			fmt.Fprintf(&b, "… %s of %s characters of the snapshot were cut at the "+
				"emergency cap (%s characters) and this is the head of it.\n",
				thousands(in.Cut.Gone()), thousands(in.Cut.Full), thousands(in.Cut.Cap))
		}
		b.WriteString("</snapshot>\n")
	}
	return b.String()
}

func BrowserImageNote(artifactID string) string {
	return fmt.Sprintf("That page had no snapshot worth reading, so the image attached to "+
		"this message is the browser window. It is stored as artifact %s of this task.", artifactID)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

type SnapshotCut struct {
	Full  int
	Shown int
	Cap   int
}

func (c SnapshotCut) Cut() bool { return c.Full > c.Shown }

func (c SnapshotCut) Gone() int {
	if !c.Cut() {
		return 0
	}
	return c.Full - c.Shown
}

func TrimSnapshot(snapshot string, budget int) (string, SnapshotCut) {
	if budget <= 0 || len(snapshot) <= budget {
		return snapshot, SnapshotCut{}
	}
	cut := snapshot[:budget]

	if at := strings.LastIndexByte(cut, '\n'); at > budget/2 {
		cut = cut[:at]
	}
	return cut, SnapshotCut{Full: len(snapshot), Shown: len(cut), Cap: budget}
}

func thousands(n int) string {
	digits := strconv.Itoa(n)
	var b strings.Builder
	for i, digit := range []byte(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(digit)
	}
	return b.String()
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func HasWholeSnapshot(output string) bool {
	return strings.Contains(output, "<snapshot cut=")
}

type LookOutput struct {
	Tabs string

	Dialog string

	URL, Title string

	ScreenshotID string
	PageID       string

	Err string

	Failed string
}

func LookAnswer(in LookOutput) string {
	var b strings.Builder
	if tabs := strings.TrimSpace(in.Tabs); tabs != "" {
		b.WriteString(tabs)
		b.WriteString("\n")
	}

	if in.Failed != "" {
		fmt.Fprintf(&b, "The screen could not be photographed (%s). ", oneLine(in.Failed))
	}
	switch {
	case in.Err != "":
		fmt.Fprintf(&b, "What is open on the screen could not be read (%s).", oneLine(in.Err))
	case strings.TrimSpace(in.Dialog) == "":
		b.WriteString("No dialog is open.")
	default:
		fmt.Fprintf(&b, "The dialog in front of the page says: %s", oneLine(in.Dialog))
	}
	if page := pageIs(in.URL, in.Title); page != "" {
		b.WriteString(" " + page)
	}
	if in.ScreenshotID != "" {
		b.WriteString("\n\n" + shotLines(in.ScreenshotID, in.PageID, "as it is now",
			"taken for this call"))
	}
	return b.String()
}

// shotLines names the screenshot artifacts of one picture: the browser window,
// and the whole page where the browser captured it.
func shotLines(window, page, when, how string) string {
	if page == "" {
		return fmt.Sprintf("[screenshot %s] — the browser window %s, %s and stored as an "+
			"artifact of this task. The whole page was not captured.\n", window, when, how)
	}
	return fmt.Sprintf("[screenshot %s] — the whole page %s, top to bottom.\n"+
		"[screenshot %s] — the browser window %s, as a person at the screen saw it.\n"+
		"Both were %s and are stored as artifacts of this task.\n", page, when, window, when, how)
}

func pageIs(url, title string) string {
	url, title = strings.TrimSpace(url), oneLine(title)
	switch {
	case url == "" && title == "":
		return ""
	case title == "":
		return "The page is " + url + "."
	case url == "":
		return fmt.Sprintf("The page is %q.", title)
	}
	return fmt.Sprintf("The page is %q at %s.", title, url)
}

func AskedImageNote(artifactID, view string) string {
	return fmt.Sprintf("The image attached to this message is the screenshot you took: %s. "+
		"It is stored as artifact %s of this task.", ShotView(view), artifactID)
}

const (
	ViewWindow  = "window"
	ViewPage    = "page"
	ViewElement = "element"
)

func ShotView(view string) string {
	switch view {
	case ViewPage:
		return "the whole page, top to bottom"
	case ViewElement:
		return "one part of the page"
	}
	return "the browser window"
}

// How a screenshot came to be taken: the worker asked for it, or it was taken
// automatically after an action.
const (
	TakenAsked = "asked"
	TakenAfter = "automatic"
)

func ShotTaken(taken string) string {
	if taken == TakenAsked {
		return "asked for by the worker"
	}
	return "taken automatically"
}

func LookImageNote(windowID, pageID string, whole bool) string {
	if whole {
		return fmt.Sprintf("The image attached to this message is the whole page, top to "+
			"bottom. It is stored as artifact %s of this task. Artifact %s is the browser "+
			"window.", pageID, windowID)
	}
	note := fmt.Sprintf("The image attached to this message is the browser window, as a "+
		"person sitting in front of it would see it. Where it and the page's tree disagree, "+
		"the picture is what the owner would have seen. It is stored as artifact %s of this "+
		"task.", windowID)
	if pageID != "" {
		note += fmt.Sprintf(" Artifact %s is the whole page, top to bottom.", pageID)
	}
	return note
}

const ScreenClock = "15:04"

func ScreenNote(at time.Time, note string) string {
	return fmt.Sprintf("<screen at=%q>\n%s\n</screen>", at.Format(ScreenClock), note)
}

var screenAt = regexp.MustCompile(`<screen at="([^"]*)">`)

const FindMatches = 12

type FoundOutput struct {
	Tabs string

	Words string

	Lines []string

	More int

	Err string
}

func FoundAnswer(in FoundOutput) string {
	var b strings.Builder
	if tabs := strings.TrimSpace(in.Tabs); tabs != "" {
		b.WriteString(tabs)
		b.WriteString("\n")
	}
	if in.Err != "" {
		fmt.Fprintf(&b, "The page could not be read (%s).", oneLine(in.Err))
		return b.String()
	}
	if len(in.Lines) == 0 {
		fmt.Fprintf(&b, "Nothing on this page says %q. It may be inside a frame, or the "+
			"page may call it something else.", in.Words)
		return b.String()
	}
	fmt.Fprintf(&b, "%s %q:\n", linesSaying(len(in.Lines)), in.Words)
	for _, line := range in.Lines {
		b.WriteString(strings.TrimRight(line, " \t") + "\n")
	}
	if in.More > 0 {
		fmt.Fprintf(&b, "and %d more like them.\n", in.More)
	}
	return b.String()
}

func linesSaying(n int) string {
	if n == 1 {
		return "One line on this page says"
	}
	return fmt.Sprintf("%d lines on this page say", n)
}
