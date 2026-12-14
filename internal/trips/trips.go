package trips

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Dir = "trips"

const (
	KindGuard = "loop_guard"

	KindGaveUp = "gave_up"

	KindFailedPress = "failed_press"

	KindHandback = "handback"

	KindNotOnPage = "not_on_page"
)

const (
	FileTrip       = "trip.json"
	FileSnapshot   = "snapshot.yaml"
	FileScreenshot = "screenshot.png"
	FilePage       = "page.html"
	FileVisible    = "visible.txt"

	FramesDir = "frames"
)

const Redacted = "[redacted]"

type Call struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

type Verdict struct {
	Stuck    bool   `json:"stuck"`
	Reason   string `json:"reason,omitempty"`
	Next     string `json:"next,omitempty"`
	Question string `json:"question,omitempty"`
}

type Tab struct {
	URL     string `json:"url,omitempty"`
	Title   string `json:"title,omitempty"`
	Current bool   `json:"current,omitempty"`
}

type Frame struct {
	URL  string `json:"url,omitempty"`
	HTML string `json:"html,omitempty"`
}

type Page struct {
	URL    string  `json:"url,omitempty"`
	Title  string  `json:"title,omitempty"`
	Tabs   []Tab   `json:"tabs,omitempty"`
	HTML   string  `json:"html,omitempty"`
	Frames []Frame `json:"frames,omitempty"`
	Styles string  `json:"styles,omitempty"`
	Text   string  `json:"text,omitempty"`
}

type Trip struct {
	ID     string `json:"id"`
	TaskID string `json:"task"`
	StepID string `json:"step"`
	Kind   string `json:"kind"`

	Rule string `json:"rule,omitempty"`

	Call *Call `json:"call,omitempty"`

	Reason string `json:"reason,omitempty"`

	Verdict *Verdict `json:"verdict,omitempty"`
	URL     string   `json:"url,omitempty"`
	Title   string   `json:"title,omitempty"`
	Tabs    []Tab    `json:"tabs,omitempty"`
	At      string   `json:"at"`
	Model   string   `json:"model,omitempty"`
	Commit  string   `json:"commit,omitempty"`

	Files []string `json:"files"`

	Note string `json:"note,omitempty"`
}

type Capture struct {
	DataDir  string
	TaskID   string
	StepID   string
	Kind     string
	Rule     string
	Call     *Call
	Reason   string
	Snapshot string

	Screenshot []byte

	Page    Page
	PageErr string
	Model   string
	Commit  string
	At      time.Time

	Scrub func(string) string
}

var writing sync.Mutex

func Write(c Capture) (Trip, error) {
	writing.Lock()
	defer writing.Unlock()
	if strings.TrimSpace(c.DataDir) == "" {
		return Trip{}, errors.New("a trip needs a data directory to be written under")
	}
	at := c.At
	if at.IsZero() {
		at = time.Now()
	}
	root := filepath.Join(c.DataDir, Dir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Trip{}, err
	}
	id := fmt.Sprintf("%s-%s-%d", c.TaskID, c.StepID, next(root, c.TaskID, c.StepID))
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Trip{}, err
	}

	clean := func(text string) string {
		if c.Scrub == nil {
			return text
		}
		return c.Scrub(text)
	}
	trip := Trip{
		ID: id, TaskID: c.TaskID, StepID: c.StepID, Kind: c.Kind, Rule: c.Rule,
		Reason: clean(c.Reason), URL: c.Page.URL, Title: c.Page.Title,
		Tabs: c.Page.Tabs, At: at.UTC().Format(time.RFC3339),
		Model: c.Model, Commit: c.Commit, Files: []string{FileTrip},
	}
	if c.Call != nil {
		trip.Call = &Call{Name: c.Call.Name, Arguments: clean(c.Call.Arguments)}
	}
	notes := []string{}
	if c.PageErr != "" {
		notes = append(notes, "the page could not be read: "+clean(c.PageErr))
	}

	write := func(name, body string) {
		if strings.TrimSpace(body) == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			notes = append(notes, name+" was not written: "+err.Error())
			return
		}
		trip.Files = append(trip.Files, name)
	}

	write(FileSnapshot, clean(c.Snapshot))
	if len(c.Screenshot) > 0 {
		path := filepath.Join(dir, FileScreenshot)
		if err := os.WriteFile(path, c.Screenshot, 0o644); err != nil {
			notes = append(notes, FileScreenshot+" was not written: "+err.Error())
		} else {
			trip.Files = append(trip.Files, FileScreenshot)
		}
	} else {
		notes = append(notes, "no screenshot could be taken")
	}

	if trip.URL == "" {
		trip.URL = urlOfSnapshot(c.Snapshot)
	}
	write(FilePage, clean(replayable(c.Page)))
	write(FileVisible, clean(c.Page.Text))
	for i, frame := range c.Page.Frames {
		body := clean(StripScripts(frame.HTML))
		if strings.TrimSpace(body) == "" {
			continue
		}
		name := filepath.Join(FramesDir, strconv.Itoa(i)+".html")
		if err := os.MkdirAll(filepath.Join(dir, FramesDir), 0o755); err != nil {
			notes = append(notes, name+" was not written: "+err.Error())
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			notes = append(notes, name+" was not written: "+err.Error())
			continue
		}
		trip.Files = append(trip.Files, filepath.ToSlash(name))
	}
	trip.Note = strings.Join(notes, "; ")
	if err := writeTrip(dir, trip); err != nil {
		return Trip{}, err
	}
	return trip, nil
}

func replayable(page Page) string {
	html := StripScripts(page.HTML)
	if strings.TrimSpace(html) == "" {
		return ""
	}
	styles := strings.TrimSpace(page.Styles)
	if styles == "" {
		return html
	}
	block := "<style data-errata=\"inlined at capture\">\n" + styles + "\n</style>\n"

	if at := strings.Index(strings.ToLower(html), "</head>"); at >= 0 {
		return html[:at] + block + html[at:]
	}
	return block + html
}

func next(root, taskID, stepID string) int {
	prefix := taskID + "-" + stepID + "-"
	highest := 0
	entries, err := os.ReadDir(root)
	if err != nil {
		return 1
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), prefix))
		if err == nil && n > highest {
			highest = n
		}
	}
	return highest + 1
}

func writeTrip(dir string, trip Trip) error {
	raw, err := json.MarshalIndent(trip, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, FileTrip), append(raw, '\n'), 0o644)
}

func Recently(dataDir, stepID, url, call string, at time.Time, within time.Duration) bool {
	writing.Lock()
	defer writing.Unlock()
	for _, trip := range list(dataDir) {
		if trip.StepID != stepID || trip.URL != url || callOf(trip) != call {
			continue
		}
		when, err := time.Parse(time.RFC3339, trip.At)
		if err != nil {
			continue
		}
		if at.Sub(when) < within {
			return true
		}
	}
	return false
}

func callOf(trip Trip) string {
	if trip.Call == nil {
		return ""
	}
	return trip.Call.Name + " " + trip.Call.Arguments
}

func List(dataDir string) ([]Trip, error) {
	root := filepath.Join(dataDir, Dir)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return []Trip{}, nil
	}
	out := list(dataDir)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out, nil
}

func list(dataDir string) []Trip {
	root := filepath.Join(dataDir, Dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]Trip, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		trip, err := Read(dataDir, entry.Name())
		if err != nil {
			continue
		}
		out = append(out, trip)
	}
	return out
}

func Read(dataDir, id string) (Trip, error) {
	dir, err := Bundle(dataDir, id)
	if err != nil {
		return Trip{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, FileTrip))
	if err != nil {
		return Trip{}, err
	}
	var trip Trip
	if err := json.Unmarshal(raw, &trip); err != nil {
		return Trip{}, err
	}
	if trip.ID == "" {
		trip.ID = id
	}
	return trip, nil
}

func Bundle(dataDir, id string) (string, error) {
	root := filepath.Join(dataDir, Dir)
	dir := filepath.Join(root, filepath.Clean("/"+id))
	if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return "", errors.New("that is not a trip in this data directory")
	}
	return dir, nil
}

func File(dataDir, id, name string) (string, error) {
	dir, err := Bundle(dataDir, id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, filepath.Clean("/"+name))
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return "", errors.New("that file is not in this trip")
	}
	return path, nil
}

const (
	MaxHTML = 2 << 20

	MaxStyles = 256 << 10

	MaxText = 256 << 10

	MaxFrames = 8
)

const pageProbe = `async (page) => { /* errata:capture */
const out = { url: '', title: '', tabs: [], html: '', frames: [], styles: '', text: '' };
const cap = (t, n) => { t = t || ''; return t.length > n ? t.slice(0, n) : t; };
try { out.url = page.url() || ''; } catch (e) {}
try { out.title = await page.title(); } catch (e) {}
try {
  for (const p of page.context().pages()) {
    let u = '', t = '';
    try { u = p.url() || ''; } catch (e) {}
    try { t = await p.title(); } catch (e) {}
    out.tabs.push({ url: u, title: t, current: p === page });
  }
} catch (e) {}
try { out.html = cap(await page.evaluate(
  () => document.documentElement.outerHTML), %d); } catch (e) {}
try { out.text = cap(await page.evaluate(
  () => (document.body && document.body.innerText) || ''), %d); } catch (e) {}
try { out.styles = cap(await page.evaluate(() => {
  let css = '';
  for (const sheet of Array.from(document.styleSheets)) {
    try { for (const rule of Array.from(sheet.cssRules)) css += rule.cssText + '\n'; }
    catch (e) {}
  }
  return css;
}), %d); } catch (e) {}
try {
  for (const f of page.frames()) {
    if (f === page.mainFrame() || out.frames.length >= %d) continue;
    let u = '', h = '';
    try { u = f.url() || ''; } catch (e) {}
    try { h = cap(await f.evaluate(() => document.documentElement.outerHTML), %d); } catch (e) {}
    if (h) out.frames.push({ url: u, html: h });
  }
} catch (e) {}
return JSON.stringify({ errata: true, frame: '', value: JSON.stringify(out) });
}`

const CaptureMarker = "errata:capture"

func IsCapture(code string) bool { return strings.Contains(code, CaptureMarker) }

func PageCode() string {
	return fmt.Sprintf(pageProbe, MaxHTML, MaxText, MaxStyles, MaxFrames, MaxHTML)
}

func ParsePage(value string) (Page, error) {
	var page Page
	if err := json.Unmarshal([]byte(strings.TrimSpace(value)), &page); err != nil {
		return Page{}, fmt.Errorf("the page's answer could not be read: %w", err)
	}
	return page, nil
}

var scripts = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>|<script\b[^>]*/>`)

func StripScripts(html string) string {
	return scripts.ReplaceAllString(html, "")
}

func Scrub(text string, secrets []string) string {
	if text == "" {
		return text
	}
	for _, secret := range secrets {

		if len(strings.TrimSpace(secret)) < 4 {
			continue
		}
		text = strings.ReplaceAll(text, secret, Redacted)
	}
	return text
}

func urlOfSnapshot(snapshot string) string {
	for _, line := range strings.Split(snapshot, "\n") {
		if rest, found := strings.CutPrefix(strings.TrimSpace(line), "- Page URL:"); found {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}
