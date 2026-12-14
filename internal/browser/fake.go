package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/mcp"
	"errata-agent/internal/trips"
)

type Fake struct {
	Screens [][]byte

	LiveView string

	OpenErr     error
	ToolsErr    error
	ReattachErr error

	ToolList []mcp.Tool

	Snapshots []string

	PageScreens [][]byte

	Addresses map[string]FakeAddress

	AddressErr error

	Answer func(name string, args map[string]any) (mcp.CallResult, error)

	Refs map[string]string

	Covered map[string]FakeCover

	Submitters map[string]FakeForm

	Fields map[string]*FakeField

	Cursor *FakeForm

	PDF []byte

	PrintErr error

	// OneAtATime makes the fake hold each profile by one session at a time,
	// in a queue, as the local browser does.
	OneAtATime bool

	// Copies makes the fake open read copies, as the local browser does.
	Copies bool

	CopyErr error

	mu       sync.Mutex
	sessions []*FakeSession
	queues   map[string]*profileQueue
	copies   int
}

const DefaultFakeSnapshot = `- Page URL: https://supplier.example/order
- Page Title: FW-220 — order
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - heading "The fake browser, a supplier order page" [level=1] [ref=e2]
  - textbox "Quantity" [ref=e3]
  - button "Place order" [ref=e4]
  - link "Delivery and returns" [ref=e5]
  - paragraph [ref=e6]: FW-220, $12.48 per unit, delivered to the Portland warehouse.
  - paragraph [ref=e7]: Order total: $499.20 for 40 units.
` + "```"

var DefaultFakeTools = []mcp.Tool{
	fakeTool("browser_navigate", "Navigate to a URL", `{"type":"object",
		"properties":{"url":{"type":"string","description":"The URL to navigate to"}},
		"required":["url"]}`),
	fakeTool("browser_snapshot", "Capture accessibility snapshot of the current page",
		`{"type":"object","properties":{}}`),
	fakeTool("browser_click", "Perform click on a web page", `{"type":"object",
		"properties":{"element":{"type":"string","description":"Human-readable element description"},
		"target":{"type":"string","description":"Exact target element reference from the page snapshot"}},
		"required":["target"]}`),
	fakeTool("browser_type", "Type text into editable element", `{"type":"object",
		"properties":{"element":{"type":"string"},"target":{"type":"string"},
		"text":{"type":"string"}},"required":["target","text"]}`),
}

type FakeAddress struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TestID string `json:"testid"`
}

var DefaultFakeAddresses = map[string]FakeAddress{
	"e3": {Name: "quantity"},
	"e4": {ID: "place-order"},
}

var DefaultFakeRefs = map[string]string{
	"e2": `heading "The fake browser, a supplier order page"`,
	"e3": `textbox "Quantity"`,
	"e4": `button "Place order"`,
	"e5": `link "Delivery and returns"`,
}

type FakeForm struct {
	Action string `json:"action"`
	Method string `json:"method"`
}

type FakeCover struct {
	What string
}

func AriaRef(code string) string {
	_, rest, found := strings.Cut(code, "aria-ref=")
	if !found {
		return ""
	}
	end := strings.IndexAny(rest, `"'\ `)
	if end < 0 {
		return rest
	}
	return rest[:end]
}

func fakeTool(name, description, schema string) mcp.Tool {
	return mcp.Tool{Name: name, Description: description, InputSchema: json.RawMessage(schema)}
}

func NewFake() *Fake { return &Fake{} }

func (f *Fake) ID() string { return "fake" }

func (f *Fake) Open(ctx context.Context, profile string) (Session, error) {
	if f.OpenErr != nil {
		return nil, f.OpenErr
	}
	liveView := f.LiveView
	if liveView == "" {
		liveView = "https://fake.invalid/live/" + sanitiseProfile(profile, "clean")
	}
	f.mu.Lock()
	session := &FakeSession{
		fake: f, profile: profile, liveView: liveView,
		id: fmt.Sprintf("fake-session-%d", len(f.sessions)+1),
	}
	f.sessions = append(f.sessions, session)
	f.mu.Unlock()
	if !f.OneAtATime {
		return session, nil
	}
	session.queue = f.queueFor(profile)
	held, waited, err := session.queue.take(ctx, session.id)
	session.waitedFor, session.waited = held, waited
	if err != nil {
		session.mu.Lock()
		session.closed++
		session.mu.Unlock()
		return nil, waitError(held, waited, err)
	}
	return session, nil
}

func (f *Fake) ReadCopies() bool { return f.Copies }

func (f *Fake) OpenCopy(_ context.Context, profile string, most int) (Session, error) {
	if !f.Copies {
		return nil, ErrNoCopies
	}
	if f.CopyErr != nil {
		return nil, f.CopyErr
	}
	liveView := f.LiveView
	if liveView == "" {
		liveView = "https://fake.invalid/live/" + sanitiseProfile(profile, "clean")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.copies >= most {
		return nil, ErrCopiesFull
	}
	f.copies++
	session := &FakeSession{
		fake: f, profile: profile, copy: true,
		id: fmt.Sprintf("fake-session-%d", len(f.sessions)+1),
	}
	session.liveView = liveView + "/" + session.id
	f.sessions = append(f.sessions, session)
	return session, nil
}

func (f *Fake) OpenCopies() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.copies
}

func (f *Fake) Waiting(profile string) []string {
	if !f.OneAtATime {
		return nil
	}
	return f.queueFor(profile).queued()
}

func (f *Fake) queueFor(profile string) *profileQueue {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queues == nil {
		f.queues = map[string]*profileQueue{}
	}
	queue, found := f.queues[profile]
	if !found {
		queue = newProfileQueue()
		f.queues[profile] = queue
	}
	return queue
}

func (f *Fake) Reattach(_ context.Context, sessionID string) (Session, error) {
	if f.ReattachErr != nil {
		return nil, f.ReattachErr
	}
	for _, session := range f.Sessions() {
		if session.id != sessionID {
			continue
		}
		if session.Closed() > 0 {
			return nil, fmt.Errorf("the fake browser %s was closed", sessionID)
		}
		session.mu.Lock()
		session.reattached++
		session.mu.Unlock()
		return session, nil
	}
	return nil, fmt.Errorf("the fake browser has no session %s", sessionID)
}

func (f *Fake) Tools(_ context.Context, session Session) (Toolbox, error) {
	if f.ToolsErr != nil {
		return nil, f.ToolsErr
	}
	own, ok := session.(*FakeSession)
	if !ok {
		return nil, fmt.Errorf("the fake browser was handed a %T", session)
	}
	own.mu.Lock()
	own.drivers++
	own.mu.Unlock()
	return &fakeToolbox{session: own}, nil
}

func (f *Fake) Sessions() []*FakeSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*FakeSession(nil), f.sessions...)
}

func (f *Fake) Last() *FakeSession {
	sessions := f.Sessions()
	if len(sessions) == 0 {
		return nil
	}
	return sessions[len(sessions)-1]
}

type FakeSession struct {
	fake     *Fake
	id       string
	profile  string
	liveView string

	mu         sync.Mutex
	calls      []string
	snapshots  int
	shots      int
	pageShots  int
	closed     int
	toolboxes  int
	drivers    int
	reattached int
	printed    []string

	queue     *profileQueue
	waitedFor string
	waited    time.Duration

	copy bool
}

func (s *FakeSession) Copy() (CopyInfo, bool) {
	if !s.copy {
		return CopyInfo{}, false
	}
	return CopyInfo{From: "profile", Bytes: 1, Files: 1}, true
}

func (s *FakeSession) Profile() string { return s.profile }

func (s *FakeSession) SessionID() string { return s.id }

func (s *FakeSession) Reattachments() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reattached
}

func (s *FakeSession) Drivers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drivers
}

func (s *FakeSession) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *FakeSession) Actions() []string {
	out := []string{}
	for _, call := range s.Calls() {
		if strings.HasPrefix(call, "browser_snapshot") || trips.IsCapture(call) ||
			IsAddressProbe(call) || IsShapeProbe(call) || IsReadBack(call) ||
			openingCall(call) {
			continue
		}
		out = append(out, call)
	}
	return out
}

var homePage = regexp.MustCompile(`^[^"]*/home/[0-9a-f]{32}$`)

func IsStartPage(url string) bool {
	return url == "about:blank" || homePage.MatchString(url)
}

func openingCall(call string) bool {
	if strings.HasPrefix(call, "browser_tabs ") {
		return true
	}
	const opening = `browser_navigate {"url":"`
	if !strings.HasPrefix(call, opening) || !strings.HasSuffix(call, `"}`) {
		return false
	}
	return IsStartPage(call[len(opening) : len(call)-2])
}

func (s *FakeSession) Shots() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shots
}

func (s *FakeSession) Closed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *FakeSession) ToolboxesClosed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolboxes
}

func (s *FakeSession) Screenshot(context.Context) ([]byte, error) {
	s.mu.Lock()
	n := s.shots
	s.shots++
	s.mu.Unlock()
	if n < len(s.fake.Screens) {
		return s.fake.Screens[n], nil
	}
	return OnePixelPNG, nil
}

func (s *FakeSession) PageShot(context.Context) ([]byte, error) {
	s.mu.Lock()
	n := s.pageShots
	s.pageShots++
	s.mu.Unlock()
	if n < len(s.fake.PageScreens) {
		return s.fake.PageScreens[n], nil
	}
	return OnePixelPNG, nil
}

func (s *FakeSession) Print(_ context.Context, html string) ([]byte, error) {
	s.mu.Lock()
	s.printed = append(s.printed, html)
	s.mu.Unlock()
	if s.fake.PrintErr != nil {
		return nil, s.fake.PrintErr
	}
	if len(s.fake.PDF) > 0 {
		return s.fake.PDF, nil
	}
	return OnePagePDF, nil
}

func (s *FakeSession) Printed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.printed...)
}

func (s *FakeSession) CDPURL() string { return "ws://fake.invalid/devtools/browser/fake" }

func (s *FakeSession) LiveViewURL() string { return s.liveView }

func (s *FakeSession) Close(context.Context) error {
	s.mu.Lock()
	s.closed++
	first := s.closed == 1
	s.mu.Unlock()
	if s.queue != nil {
		s.queue.give(s.id)
	}
	if s.copy && first {
		s.fake.mu.Lock()
		s.fake.copies--
		s.fake.mu.Unlock()
	}
	return nil
}

func (s *FakeSession) Waited() (string, time.Duration) { return s.waitedFor, s.waited }

func (s *FakeSession) nextSnapshot() string {
	s.mu.Lock()
	n := s.snapshots
	s.snapshots++
	s.mu.Unlock()
	pages := s.fake.Snapshots
	if len(pages) == 0 {
		return DefaultFakeSnapshot
	}
	if n >= len(pages) {
		n = len(pages) - 1
	}
	return pages[n]
}

type fakeToolbox struct{ session *FakeSession }

func (t *fakeToolbox) Tools(context.Context) ([]mcp.Tool, error) {
	if len(t.session.fake.ToolList) > 0 {
		return append([]mcp.Tool(nil), t.session.fake.ToolList...), nil
	}
	return append([]mcp.Tool(nil), DefaultFakeTools...), nil
}

func (t *fakeToolbox) Call(_ context.Context, name string, args map[string]any) (mcp.CallResult, error) {
	encoded, _ := json.Marshal(args)
	session := t.session
	session.mu.Lock()
	session.calls = append(session.calls, name+" "+string(encoded))
	gone := session.closed > 0
	session.mu.Unlock()

	if gone {
		return mcp.CallResult{}, fmt.Errorf("session %s is closed", session.id)
	}

	if name == "browser_snapshot" {
		return mcp.CallResult{Text: session.nextSnapshot()}, nil
	}

	if code, _ := args["code"].(string); IsAddressProbe(code) {
		return session.fake.addresses(code)
	}
	if code, _ := args["code"].(string); len(session.fake.Fields) > 0 {
		if answer, known := session.fake.field(code); known {
			return answer, nil
		}
	}
	if session.fake.Answer != nil {
		return session.fake.Answer(name, args)
	}

	if code, _ := args["code"].(string); AriaRef(code) != "" {
		return session.ariaRef(code)
	}

	code, _ := args["code"].(string)
	if answer, sensed := session.fake.senses(code); sensed {
		return answer, nil
	}
	return mcp.CallResult{Text: "### Result\n" + name + " ran on the fake browser."}, nil
}

func (f *Fake) addresses(code string) (mcp.CallResult, error) {
	if f.AddressErr != nil {
		return mcp.CallResult{}, f.AddressErr
	}
	found := map[string]FakeAddress{}
	known := f.Addresses
	if known == nil {
		known = DefaultFakeAddresses
	}
	for ref, address := range known {

		if strings.Contains(code, `"`+ref+`"`) {
			found[ref] = address
		}
	}
	value, err := json.Marshal(found)
	if err != nil {
		return mcp.CallResult{}, err
	}
	envelope, err := json.Marshal(map[string]any{
		"errata": true, "frame": "", "value": string(value),
	})
	if err != nil {
		return mcp.CallResult{}, err
	}
	return mcp.CallResult{Text: string(envelope)}, nil
}

func (s *FakeSession) AriaRefAnswer(code string) (mcp.CallResult, error) {
	return s.ariaRef(code)
}

func (s *FakeSession) ariaRef(code string) (mcp.CallResult, error) {
	f := s.fake
	known := f.Refs
	if known == nil {
		known = DefaultFakeRefs
	}
	ref := AriaRef(code)
	said, resolves := known[ref]
	if !resolves {

		return mcp.CallResult{IsError: true, Text: "Error: " + MissingMarker}, nil
	}

	if want, guarded := GuardWords(code); guarded &&
		!strings.Contains(strings.ToLower(said), strings.ToLower(want)) {
		return mcp.CallResult{IsError: true,
			Text: "Error: the address points at: " + said}, nil
	}

	if cover, over := f.Covered[ref]; over && IsActing(code) {
		return mcp.CallResult{IsError: true,
			Text: "Error: " + CoveredMarker + cover.What}, nil
	}

	if answer, sensed := f.senses(code); sensed {
		return answer, nil
	}
	return mcp.CallResult{Text: `{"errata":true,"frame":"","value":"clicked"}`}, nil
}

func (f *Fake) senses(code string) (mcp.CallResult, bool) {
	if !strings.Contains(code, SubmitsValue) {
		return mcp.CallResult{}, false
	}
	form, submits := f.submitter(code)
	if !submits {
		return mcp.CallResult{}, false
	}
	said, err := json.Marshal(form)
	if err != nil {
		return mcp.CallResult{}, false
	}
	envelope, err := json.Marshal(map[string]any{
		"errata": true, "frame": "", "value": SubmitsValue + string(said),
	})
	if err != nil {
		return mcp.CallResult{}, false
	}
	return mcp.CallResult{Text: string(envelope)}, true
}

func (f *Fake) submitter(code string) (FakeForm, bool) {
	if strings.Contains(code, "document.activeElement") {
		if f.Cursor == nil {
			return FakeForm{}, false
		}
		return *f.Cursor, true
	}
	ref := AriaRef(code)
	for key, form := range f.Submitters {
		if (ref != "" && key == ref) || strings.Contains(code, `"`+key+`"`) {
			return form, true
		}
	}
	return FakeForm{}, false
}

func (t *fakeToolbox) Close() error {
	t.session.mu.Lock()
	t.session.toolboxes++
	t.session.mu.Unlock()
	return nil
}

func sanitiseProfile(name, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return fallback
	}
	if len(out) > 255 {
		out = out[:255]
	}
	return out
}
