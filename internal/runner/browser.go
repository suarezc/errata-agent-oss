package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/google"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const (
	SnapshotTool = "browser_snapshot"

	ScreenshotTool = "browser_take_screenshot"

	ShotMIME = "image/png"
)

var ToolsWithheld = map[string]bool{
	"browser_evaluate":         true,
	"browser_run_code_unsafe":  true,
	"browser_close":            true,
	"browser_install":          true,
	"browser_resize":           true,
	"browser_network_requests": true,
	"browser_network_request":  true,
	"browser_console_messages": true,
	"browser_hover":            true,
	"browser_drop":             true,
	"browser_find":             true,
	SnapshotTool:               true,
}

const MousePrefix = "browser_mouse_"

func Withheld(name string) bool {
	return ToolsWithheld[name] || strings.HasPrefix(name, MousePrefix)
}

var ToolsByRef = map[string]bool{
	"browser_click":         true,
	"browser_type":          true,
	"browser_select_option": true,
	"browser_press_key":     true,
	"browser_fill_form":     true,
}

func (r *Runner) browserProvider() browser.Provider {
	if r.Browser != nil {
		return r.Browser
	}

	provider, err := browser.FromEnv()
	if err != nil {
		return browser.NewFake()
	}
	return provider
}

const EventBrowserPage = "browser.page"

const (
	SnapshotWhole = "whole"

	SnapshotCompact = "compact"
)

func (r *Runner) snapshotForm() string {
	if strings.EqualFold(strings.TrimSpace(r.SnapshotForm), SnapshotWhole) {
		return SnapshotWhole
	}
	return SnapshotCompact
}

func (r *Runner) snapshotBudget() int {
	if r.SnapshotBudget > 0 {
		return r.SnapshotBudget
	}
	return prompts.SnapshotBudget
}

type browserRun struct {
	runner   *Runner
	task     store.Task
	step     store.Step
	eventIDs store.EventIDs
	provider browser.Provider
	session  browser.Session
	toolbox  browser.Toolbox
	tools    *browserTools
	liveView string

	opening string

	bootMs int64

	drove bool

	keep bool

	parked bool
	closed bool
}

func (r *Runner) openBrowser(ctx context.Context, task store.Task, step store.Step,
	caller *Caller, eventIDs store.EventIDs, secrets *Secrets,
	trail *Trail) (*browserRun, *stepFailure) {

	provider := r.browserProvider()
	run := &browserRun{
		runner: r, task: task, step: step, eventIDs: eventIDs, provider: provider,
	}

	started := time.Now()

	copies := r.readCopies(provider)
	if !copies {
		r.yieldParked(ctx, step.ID)
	}
	session, reattached := r.reattach(ctx, provider, step, eventIDs)
	warm, bootMs := false, int64(0)
	if session != nil && !browser.IsCopy(session) {
		r.makeWay(ctx, provider)
	}
	if session == nil {
		if standing, boot, took := r.takeWarm(ctx, provider, eventIDs); took {
			session, warm, bootMs = standing, true, boot
		}
	}
	fresh := false
	if session == nil && copies {
		opened, err := provider.Open(browser.Immediate(ctx, step.ID), browser.AgentProfile)
		switch {
		case err == nil:
			session, fresh = opened, true
		case !errors.Is(err, browser.ErrBusy):
			return nil, &stepFailure{Class: ClassTool, Rule: "browser_unavailable",
				Summary: "the browser would not open: " + err.Error()}
		}
		if session == nil {
			session = r.readCopy(ctx, provider, step, eventIDs)
		}
		if session == nil {
			r.yieldParked(ctx, step.ID)
			if standing, boot, took := r.takeWarm(ctx, provider, eventIDs); took {
				session, warm, bootMs = standing, true, boot
			}
		}
	}
	if session == nil {
		bound := r.browserWait()
		watch := &waitWatch{r: r, step: step, eventIDs: eventIDs, bound: bound}
		claiming := browser.Bounded(ctx, step.ID, bound, func() {
			r.giveWay(context.WithoutCancel(ctx), provider)
			watch.began()
		})
		if waitless(ctx) {
			claiming = browser.Immediate(ctx, step.ID)
		}
		opened, err := provider.Open(claiming, browser.AgentProfile)
		watch.ended()
		switch {
		case err != nil && busy(err) && !waitless(ctx):
			r.recordFailedWait(eventIDs, err)
			output, report := r.noBrowser(step, eventIDs, time.Since(started))
			return nil, &stepFailure{Class: ClassTool, Rule: RuleNoBrowser, Summary: output,
				Parks: report}
		case err != nil:
			r.recordFailedWait(eventIDs, err)
			return nil, &stepFailure{Class: ClassTool, Rule: "browser_unavailable",
				Summary: "the browser would not open: " + err.Error()}
		}
		session, fresh = opened, true
	}
	run.session = session
	r.holds.put(step.ID, browserKindOf(session), r.now())

	openMs := time.Since(started).Milliseconds()

	if !warm {
		bootMs = openMs
	}
	run.bootMs = bootMs
	liveView := session.LiveViewURL()
	run.liveView = liveView

	sessionID := SessionIDOf(session)
	kind := browserKindOf(session)
	meta := map[string]any{
		"browser": provider.ID(), "liveView": liveView,

		"keptUntil": "", MetaBrowserKind: kind,
		MetaBrowserWait: "", MetaBrowserWaitSince: "", MetaBrowserHeldBy: nil,
	}
	if sessionID != "" {
		meta["kernelSession"] = sessionID
	}
	if cdp := session.CDPURL(); cdp != "" {
		meta["cdpUrl"] = cdp
	}
	_ = r.Store.SetStepMeta(step.ID, meta)
	opened := map[string]any{
		"browser": provider.ID(), "liveView": liveView, "profile": browser.AgentProfile,
		"session": sessionID, "reattached": reattached,

		"warm": warm, "ms": openMs,
	}
	if warm {
		opened["bootMs"] = bootMs
	}

	for key, value := range browser.Details(session) {
		opened[key] = value
	}
	if kind == BrowserReadCopy {
		opened["copy"] = true
	}
	if fresh {
		behind, waited := browser.Waited(session)
		r.recordWait(eventIDs, behind, waited, nil)
	}
	_ = r.Store.Append(EventBrowserOpened, eventIDs, opened)

	toolbox, err := provider.Tools(ctx, session)
	if err != nil {
		return run, &stepFailure{Class: ClassTool, Rule: "driver_unavailable",
			Summary: "the browser driver would not start: " + err.Error()}
	}
	run.toolbox, run.drove = toolbox, true

	startPage := ""
	if !reattached {
		startPage = r.startPage()
		r.startTabs(ctx, toolbox, eventIDs, startPage)
		if startPage == BlankPage {
			startPage = ""
		}
	}

	offered, err := toolbox.Tools(ctx)
	if err != nil {
		return run, &stepFailure{Class: ClassTool, Rule: "driver_silent",
			Summary: "the browser driver would not say what it can do: " + err.Error()}
	}
	if len(offeredTools(offered)) == 0 {
		return run, &stepFailure{Class: ClassTool, Rule: "no_browser_tools",
			Summary: "the browser driver offered no tools at all"}
	}

	defs := schema.Seated(schema.Worker)
	for _, def := range schema.BrowserToolDefs(offeredTools(offered)) {
		if !offers(defs, def.Name) {
			defs = append(defs, def)
		}
	}

	_, shots := turnlog.LastShot(r.Store.DataDir(), task.ID, step.ID)

	calendar := google.OpenCalendars(r.Store)
	mailboxes := google.OpenMailboxes(r.Store)
	run.tools = &browserTools{
		runner: r, caller: caller, eventIDs: eventIDs, task: task, step: step,
		session: session, toolbox: toolbox, tools: defs, shots: shots, trail: trail,
		secrets: secrets, calendar: calendar, mailboxes: mailboxes,
	}
	if page, ok := r.pages.get(step.ID); ok && reattached {
		run.tools.base, run.tools.whole, run.tools.refs = page.base, page.whole, page.refs
		run.tools.returned = true
	}
	run.opening = prompts.BrowserOpening(liveView, startPage, reattached, kind == BrowserReadCopy)
	return run, nil
}

const EventBrowserYielded = "browser.yielded"

// yieldParked takes the writable browser from a parked worker for claimant,
// since a parked holder gives way to live work.
func (r *Runner) yieldParked(ctx context.Context, claimant string) {
	r.yieldParkedOf(ctx, claimant, BrowserWritable)
}

func (r *Runner) yieldParkedOf(ctx context.Context, claimant, kind string) int {
	if r.Store == nil {
		return 0
	}
	parked, err := r.Store.ParkedSteps()
	if err != nil {
		return 0
	}
	yielded := 0
	for _, step := range parked {
		if step.ID == claimant || browserKind(step) != kind {
			continue
		}
		if r.YieldKept(ctx, step, ReasonYielded, claimant) {
			yielded++
		}
	}
	return yielded
}

const (
	MetaBrowserKind = store.MetaBrowserKind

	BrowserWritable = store.BrowserWritable

	BrowserReadCopy = store.BrowserReadCopy
)

func browserKind(step store.Step) string {
	if kind, _ := step.Meta[MetaBrowserKind].(string); kind == BrowserReadCopy {
		return BrowserReadCopy
	}
	return BrowserWritable
}

const (
	EventBrowserCopied = "browser.copied"

	EventBrowserCopyFailed = "browser.copy_failed"

	EventBrowserCopiesRemoved = "browser.copies_removed"
)

// readCopy opens a read copy of the agent profile, taking the copy of a parked
// worker when every copy is open. It returns nil when no copy opens.
func (r *Runner) readCopy(ctx context.Context, provider browser.Provider, step store.Step,
	eventIDs store.EventIDs) browser.Session {

	copier, ok := provider.(browser.Copier)
	most := r.copies()
	if !ok {
		return nil
	}
	session, err := copier.OpenCopy(ctx, browser.AgentProfile, most)
	if errors.Is(err, browser.ErrCopiesFull) &&
		r.yieldParkedOf(ctx, step.ID, BrowserReadCopy) > 0 {
		session, err = copier.OpenCopy(ctx, browser.AgentProfile, most)
	}
	if err != nil {
		if !errors.Is(err, browser.ErrCopiesFull) && !errors.Is(err, browser.ErrNoCopies) &&
			r.Store != nil {
			_ = r.Store.Append(EventBrowserCopyFailed, eventIDs, map[string]any{
				"browser": provider.ID(), "error": err.Error(),
			})
		}
		return nil
	}
	info, _ := browser.CopyOf(session)
	if r.Store != nil {
		_ = r.Store.Append(EventBrowserCopied, eventIDs, map[string]any{
			"browser": provider.ID(), "session": SessionIDOf(session),
			"from": info.From, "bytes": info.Bytes, "files": info.Files,
			"cookies": info.Cookies, "copyMs": info.CopyMs, "ms": info.Ms, "most": most,
		})
	}
	return session
}

// readCopies reports whether the provider opens read copies here. Where it does
// not, a parked worker gives up the writable browser to any open.
func (r *Runner) readCopies(provider browser.Provider) bool {
	copier, ok := provider.(browser.Copier)
	return ok && copier.ReadCopies() && r.copies() > 0
}

func (r *Runner) copies() int {
	if r.Copies != nil {
		return *r.Copies
	}
	return browser.Copies()
}

func (b *browserRun) page(ctx context.Context) (string, error) {
	if b == nil || b.toolbox == nil {
		return "", nil
	}
	return readSnapshot(ctx, b.toolbox)
}

func (b *browserRun) close(ctx context.Context) {
	if b == nil || b.session == nil || b.closed {
		return
	}
	b.closed = true
	r := b.runner
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if b.toolbox != nil {
		b.toolbox.Close()
	}
	if b.keep {
		r.keepSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, KeptForOwner)
		return
	}

	if ctx.Err() != nil || r.cancelled(b.task.ID) {
		r.closeSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, ReasonCancelled)
		return
	}

	// A parked writable browser goes to a step waiting for it; a parked holder
	// gives way to live work.
	copied, claimant := browser.IsCopy(b.session), firstWaiting(b.provider)
	if b.parked && (copied || claimant == "") {
		r.keepSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, KeptParked)
		return
	}
	if copied {
		r.closeSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, ReasonFinished)
		return
	}
	if (b.drove || b.parked) && claimant != "" {
		r.recordYield(b.eventIDs, b.provider, SessionIDOf(b.session), ReasonYielded,
			claimant, false)
		r.closeSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, ReasonYielded)
		return
	}
	if b.drove && r.keepWarm(closeCtx, b.provider, b.step, b.session, b.eventIDs, b.bootMs) {
		return
	}
	r.closeSession(closeCtx, b.provider, b.step, b.session, b.eventIDs, ReasonFinished)
}

func (r *Runner) cancelled(taskID string) bool {
	task, err := r.Store.GetTask(taskID)
	if err != nil {
		return false
	}
	return task.Status == store.TaskCancelling || task.Status == store.TaskCancelled
}

type browserTools struct {
	runner   *Runner
	caller   *Caller
	eventIDs store.EventIDs
	task     store.Task
	step     store.Step
	session  browser.Session
	toolbox  browser.Toolbox
	tools    []model.ToolDef
	shots    int

	trail *Trail

	tabs prompts.TabState

	secrets *Secrets

	calendar google.Calendars

	mailboxes google.Mailboxes

	picture []model.Item

	extra map[string]any

	expiry *expiryFill

	whole string

	// base is the last snapshot the model was shown in full.
	base string

	refs refBook

	// returned is set when the browser was reattached and the page not yet read.
	returned bool

	// asked is the image the screenshot tool returned, for the action's evidence,
	// and askedAs the view its call asked for.
	asked   []byte
	askedAs string
}

func (b *browserTools) defs() []model.ToolDef { return b.tools }

func (b *browserTools) parallel(model.FunctionCall) bool { return false }

func (b *browserTools) run(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	b.reread(ctx)
	call = b.carry(call)

	if answer, handled := b.credentials(ctx, call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.owners(ctx).vaultTools(call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.owners(ctx).shareArtifact(call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.owners(ctx).googleConnect(call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.read(call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.searchRecord(ctx, call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.calendarEvents(ctx, call); handled {
		return answer, nil, nil
	}
	if answer, handled := b.mail(ctx, call); handled {
		return answer, nil, nil
	}

	if answer, extra, handled := b.look(ctx, call); handled {
		return answer, extra, nil
	}

	if answer, extra, handled := b.closeTab(ctx, call); handled {
		return answer, extra, nil
	}

	if answer, extra, handled := b.locator(ctx, call); handled {
		return answer, extra, nil
	}

	if answer, handled := b.noSuchTool(call); handled {
		return answer, nil, nil
	}
	described := call.String()
	args := map[string]any{}
	if len(call.Arguments) > 0 {
		_ = json.Unmarshal(call.Arguments, &args)
	}

	delete(args, FileArgument)

	args = withoutNulls(args)
	for _, key := range []string{"ref", "target"} {
		if at, ok := args[key].(string); ok {
			args[key] = strings.TrimPrefix(strings.TrimSpace(at), "ref=")
		}
	}
	if call.Name == ScreenshotTool {
		args["type"] = "png"
	}
	b.said(EventBrowserIntent, map[string]any{
		"tool": call.Name, "detail": described,
	})
	started := time.Now()
	result, err := b.toolbox.Call(ctx, call.Name, args)

	outcome, raw := result.Text, ""
	switch {
	case err != nil:
		raw = err.Error()
		outcome = PlainToolError(call.Name, raw)
	case result.IsError:
		raw = result.Text
		outcome = PlainToolError(call.Name, raw)
	case strings.TrimSpace(outcome) == "":
		outcome = "ok"
	}
	if err == nil && !result.IsError && call.Name == ScreenshotTool && len(result.Images) > 0 {
		b.asked, _ = base64.StdEncoding.DecodeString(result.Images[0].Base64)
		b.askedAs = askedView(args)
	}
	return b.pageAfter(ctx, call, outcome, raw, started), b.picture, nil
}

func (b *browserTools) noSuchTool(call model.FunctionCall) (toolOutput, bool) {
	if len(b.tools) == 0 || offers(b.tools, call.Name) {
		return toolOutput{}, false
	}
	started := time.Now()
	names := make([]string, 0, len(b.tools))
	for _, def := range b.tools {
		names = append(names, def.Name)
	}
	output := fmt.Sprintf("%s %q — the tools are %s.", tools.NoSuchTool, call.Name,
		strings.Join(names, ", "))
	b.said(EventBrowserIntent, map[string]any{"tool": call.Name, "detail": call.String()})
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	b.said(EventBrowserResult, map[string]any{
		"tool": call.Name, "detail": call.String(), "outcome": oneLine(output),
		"durationMs": time.Since(started).Milliseconds(),
	})
	return toolOutput{Output: output}, true
}

func offers(defs []model.ToolDef, name string) bool {
	for _, def := range defs {
		if def.Name == name {
			return true
		}
	}
	return false
}

func (b *browserTools) pageAfter(ctx context.Context, call model.FunctionCall,
	outcome, raw string, started time.Time) toolOutput {

	r := b.runner
	described := call.String()
	b.picture = nil
	result := map[string]any{
		"tool": call.Name, "detail": described, "outcome": oneLine(outcome),
		"durationMs": time.Since(started).Milliseconds(),
	}

	for key, value := range b.extra {
		result[key] = value
	}
	b.extra = nil
	b.said(EventBrowserResult, result)
	_ = r.Store.SetStepMeta(b.step.ID, map[string]any{"lastAction": described})

	snapshot, snapErr := b.readAddressed(ctx)

	tabs, snapshot := prompts.ReadTabs(snapshot)
	line := prompts.TabLine(tabs, b.tabs)
	if tabs.Known {
		b.tabs = tabs
	}

	b.trail.Touch(PageURLOf(snapshot), time.Now())

	shot, saved := "", shotArtifacts{}
	png, shotErr, asked := b.asked, error(nil), len(b.asked) > 0
	b.asked = nil
	view := ""
	if asked {
		view = b.askedAs
	}
	if !asked {
		png, shotErr = b.session.Screenshot(ctx)
	}
	if shotErr == nil {
		b.shots++
		var page []byte
		if !asked {
			page = b.pageShot(ctx)
		}
		if path, written, storeErr := r.recordShot(b.task, b.step, b.shots, png,
			page, described, view, b.trail); storeErr == nil {
			shot, saved = path, written
		}
	}

	shown, fold, changes := snapshot, prompts.PageFold{}, prompts.PageChanges{}
	if r.snapshotForm() == SnapshotCompact && b.base != "" {
		shown, changes = prompts.ChangedSnapshot(snapshot, b.base, b.whole)
	}
	if !changes.On && r.snapshotForm() == SnapshotCompact {
		shown, fold = prompts.CompactSnapshot(snapshot, prompts.Compacting{
			Previous: b.whole, At: givenAddress(call),
		})
	}
	trimmed, cut := prompts.TrimSnapshot(shown, r.snapshotBudget())
	out := prompts.BrowserOutput{
		Tabs: line, Result: outcome, ScreenshotID: saved.Window.ID, PageID: saved.Page.ID,
		Asked: asked, View: view,
		Snapshot: trimmed, Cut: cut, Compact: fold, Changes: changes,
	}
	if snapErr != nil {
		out.SnapshotErr = snapErr.Error()
	}
	// A page can show a filled value back in its snapshot; the model is not
	// given it.
	output := r.scrub(b.step.ID, prompts.BrowserActionOutput(out))
	if fold.On {
		b.said(EventBrowserPage, map[string]any{
			"tool": call.Name, "shown": fold.Shown, "of": fold.Of,
			"foldedContainers": fold.Containers, "foldedText": fold.Text,
			"chars": len(trimmed), "whole": len(snapshot),
		})
	}

	if changes.On {
		b.said(EventBrowserPage, map[string]any{
			"tool": call.Name, "added": changes.Added, "gone": changes.Gone,
			"same": changes.Same, "chars": len(trimmed), "whole": len(snapshot),
		})
		if raw == "" {
			raw = snapshot
		}
	}
	if snapErr == nil {
		b.whole = snapshot
		b.refs.read(snapshot)
		if !changes.On {
			b.base = snapshot
		}
		r.pages.put(b.step.ID, keptPage{base: b.base, whole: b.whole, refs: b.refs})
	}
	b.caller.Action(call.Name, argumentsOf(call), output, raw, shot, time.Since(started))

	if asked && saved.Window.ID != "" {
		b.picture = append(b.picture, model.ImageItem(
			prompts.ScreenNote(prompts.InZone(r.now(), r.timezone()),
				prompts.AskedImageNote(saved.Window.ID, view)),
			base64.StdEncoding.EncodeToString(png), ShotMIME, shot))
	} else if snapErr == nil && shotErr == nil && saved.Window.ID != "" &&
		len(strings.TrimSpace(snapshot)) < prompts.SnapshotImageFloor {
		b.picture = append(b.picture, model.ImageItem(
			prompts.ScreenNote(prompts.InZone(r.now(), r.timezone()),
				prompts.BrowserImageNote(saved.Window.ID)),
			base64.StdEncoding.EncodeToString(png), ShotMIME, shot))
	}
	if len(b.picture) > 0 {
		r.shown(b.task, b.step, saved.Window.ID, "")
	}
	return toolOutput{Output: output}
}

func (b *browserTools) dialog(ctx context.Context) (string, bool) {
	probe, err := readProbe(ctx, b.toolbox, dialogCode())
	if err != nil {
		return "", false
	}
	return probe.Dialog, true
}

func (b *browserTools) read(call model.FunctionCall) (toolOutput, bool) {
	if call.Name != schema.Read {
		return toolOutput{}, false
	}
	started := time.Now()
	var in struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(call.Arguments, &in)
	output := tools.ReadRecord(b.runner.Store, in.ID, b.runner.Progress)
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	return toolOutput{Output: output}, true
}

func (b *browserTools) searchRecord(ctx context.Context, call model.FunctionCall) (toolOutput, bool) {
	if call.Name != schema.SearchRecord {
		return toolOutput{}, false
	}
	started := time.Now()
	output := tools.SearchRecordCall(ctx, b.runner.Store, call.Arguments)
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	return toolOutput{Output: output}, true
}

func (b *browserTools) calendarEvents(ctx context.Context, call model.FunctionCall) (toolOutput, bool) {
	if call.Name != schema.CalendarEvents {
		return toolOutput{}, false
	}
	started := time.Now()
	output := tools.CalendarCall(ctx, b.calendar, b.runner.timezone(), call.Arguments)
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	b.trail.TouchAll(output, started)
	return toolOutput{Output: output}, true
}

func (b *browserTools) mail(ctx context.Context, call model.FunctionCall) (toolOutput, bool) {
	started := time.Now()
	var output string
	switch call.Name {
	case schema.MailSearch:
		output = tools.MailSearchCall(ctx, b.mailboxes, b.runner.timezone(), call.Arguments)
	case schema.MailRead:
		output = tools.MailReadCall(ctx, b.mailboxes, b.runner.timezone(), call.Arguments)
	default:
		return toolOutput{}, false
	}
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	b.trail.TouchAll(output, started)
	return toolOutput{Output: output}, true
}

func offeredTools(reported []mcp.Tool) []mcp.Tool {

	byRef := named(reported, RunCodeTool)
	out := make([]mcp.Tool, 0, len(reported))
	for _, tool := range reported {
		if Withheld(tool.Name) || (byRef && ToolsByRef[tool.Name]) {
			continue
		}
		tool.InputSchema = withoutNamedFiles(tool.InputSchema)
		out = append(out, tool)
	}
	return out
}

func withoutNulls(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for name, value := range args {
		if value == nil {
			continue
		}
		out[name] = value
	}
	return out
}

const FileArgument = "filename"

func withoutNamedFiles(schema json.RawMessage) json.RawMessage {
	var node map[string]any
	if len(schema) == 0 || json.Unmarshal(schema, &node) != nil {
		return schema
	}
	properties, ok := node["properties"].(map[string]any)
	if !ok {
		return schema
	}
	if _, named := properties[FileArgument]; !named {
		return schema
	}
	delete(properties, FileArgument)
	if required, ok := node["required"].([]any); ok {
		kept := make([]any, 0, len(required))
		for _, name := range required {
			if name != FileArgument {
				kept = append(kept, name)
			}
		}
		node["required"] = kept
	}
	out, err := json.Marshal(node)
	if err != nil {
		return schema
	}
	return out
}

func readSnapshot(ctx context.Context, toolbox browser.Toolbox) (string, error) {
	result, err := toolbox.Call(ctx, SnapshotTool, nil)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// shotArtifacts are the evidence one screenshot files: the browser window
// always, and the whole page when the browser captured it.
type shotArtifacts struct {
	Window store.Artifact
	Page   store.Artifact
}

const (
	ViewWindow  = prompts.ViewWindow
	ViewPage    = prompts.ViewPage
	ViewElement = prompts.ViewElement
)

// MetaTaken holds prompts.TakenAsked or prompts.TakenAfter.
const MetaTaken = "taken"

// askedView is what a screenshot call asked to capture.
func askedView(args map[string]any) string {
	if whole, _ := args["fullPage"].(bool); whole {
		return ViewPage
	}
	for _, key := range []string{"target", "element"} {
		if part, _ := args[key].(string); strings.TrimSpace(part) != "" {
			return ViewElement
		}
	}
	return ViewWindow
}

// recordShot writes the picture the model may be shown to the turn log and
// files it and the whole page as separate artifacts, so either can be sent.
// asked is the view a call asked for, and empty for an automatic picture of
// the window.
func (r *Runner) recordShot(task store.Task, step store.Step, n int, png, page []byte,
	after string, asked string, trail *Trail) (string, shotArtifacts, error) {

	shot := turnlog.ShotPath(task.ID, step.ID, n)
	if err := turnlog.WriteShot(r.Store.DataDir(), shot, png); err != nil {
		return "", shotArtifacts{}, err
	}
	view, taken := ViewWindow, prompts.TakenAfter
	if asked != "" {
		view, taken = asked, prompts.TakenAsked
	}
	whole := ""
	if len(page) > 0 {
		path := turnlog.FilePath(task.ID, step.ID, fmt.Sprintf("page-%d.png", n))
		if err := turnlog.WriteShot(r.Store.DataDir(), path, page); err == nil {
			whole = path
		}
	}
	sources := trail.Take()
	type filing struct {
		title, body string
		meta        map[string]any
		into        *store.Artifact
	}
	file := func(view string, meta map[string]any, into *store.Artifact) filing {
		meta["contentType"], meta["shot"], meta["view"], meta[MetaTaken] =
			"image/png", n, view, taken
		return filing{
			title: fmt.Sprintf("Screenshot %d, %s — %s", n, prompts.ShotView(view), step.Title),
			body: fmt.Sprintf("%s, %s at step %s, screenshot %d.",
				capitalized(prompts.ShotView(view)), prompts.ShotTaken(taken),
				step.ID, n),
			meta: meta, into: into,
		}
	}
	var saved shotArtifacts
	filings := []filing{file(view, map[string]any{"path": shot}, &saved.Window)}
	if whole != "" {
		filings = append(filings, file(ViewPage,
			map[string]any{"path": whole, "screen": shot}, &saved.Page))
	}
	if err := r.Store.Tx(func(tx *store.Store) error {
		for _, one := range filings {
			body := one.body
			if after != "" {
				body += "\nTaken after: " + after
			}
			artifact, err := tx.AddArtifact(store.ArtifactInput{
				TaskID: task.ID, EntryID: tx.EntryUnder(task.ID),
				StepID: step.ID, Kind: store.KindEvidence,
				Title: r.scrub(step.ID, one.title),
				Body:  r.scrub(step.ID, body),
				Meta:  store.WithSources(one.meta, sources),
			})
			if err != nil {
				return err
			}
			if err := tx.Append(EventArtifactCreated, store.EventIDs{
				TaskID: task.ID, StepID: step.ID, ArtifactID: artifact.ID,
			}, map[string]any{"kind": string(store.KindEvidence), "title": artifact.Title,
				"screenshot": shot}); err != nil {
				return err
			}
			*one.into = artifact
		}
		return nil
	}); err != nil {
		return "", shotArtifacts{}, err
	}
	return shot, saved, nil
}

func capitalized(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// pageShot is the whole page, or nil when the browser cannot capture it.
func (b *browserTools) pageShot(ctx context.Context) []byte {
	shooter, ok := b.session.(browser.PageShooter)
	if !ok {
		return nil
	}
	page, err := shooter.PageShot(ctx)
	if err != nil {
		return nil
	}
	return page
}

func (b *browserTools) where(tabs prompts.TabState, snapshot string) string {
	if at := strings.TrimSpace(tabs.URL); at != "" {
		return at
	}
	if at := PageURLOf(snapshot); at != "" {
		return at
	}
	return b.trail.Last()
}
