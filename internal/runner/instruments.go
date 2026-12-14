package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/access"
	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

// ErrEntryNotOpen is a spawn for an entry that is closed or never was.
var ErrEntryNotOpen = errors.New("not an open entry")

type Spawner interface {
	Spawn(ctx context.Context, taskID, entryID, title, brief string) (string, error)

	Asked(spanID, workerID, question string)

	Steer(workerID, text string) bool

	Dismiss(ctx context.Context, workerID string) (bool, error)
}

const EventAccessDerived = access.EventDerived

const EventTurnCalls = "turn.calls"

type instruments struct {
	runner   *Runner
	caller   *Caller
	task     store.Task
	step     store.Step
	eventIDs store.EventIDs
	set      *tools.Set
	trail    *Trail

	seat    schema.Seat
	secrets *Secrets

	browser *browserRun

	timed  bool
	moment time.Time

	channel string

	given      []store.Note
	notedHosts map[string]bool

	saidKind store.ArtifactKind
}

func (i *instruments) tripBrowser() (browser.Session, browser.Toolbox) {
	if i.browser == nil {
		return nil, nil
	}
	return i.browser.session, i.browser.toolbox
}

func (i *instruments) parallel(call model.FunctionCall) bool {
	return schema.Flagged(call.Name, schema.Reads)
}

func (i *instruments) run(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {

	if !schema.Seats(i.seat, call.Name) {
		return toolOutput{Output: fmt.Sprintf("%s %q — the tools are %s.",
			tools.NoSuchTool, call.Name,
			strings.Join(schema.Names(schema.Seated(i.seat)), ", "))}, nil, nil
	}
	switch call.Name {

	case schema.Bash:
		return i.bash(ctx, call)
	case schema.BrowserOpenTool:
		return i.open(ctx, call)
	case schema.SpawnTool:
		return i.spawn(ctx, call)
	case schema.SteerTool:
		return i.steer(call)
	case schema.DismissTool:
		return i.dismiss(ctx, call)
	case schema.AskTool:
		return i.ask(ctx, call)
	case schema.WriteTool:
		return i.write(call)
	case schema.PrintTool:
		return i.print(ctx, call)

	case schema.TellTool:
		return i.tell(ctx, call)

	case schema.ReactTool:
		return i.react(ctx, call)

	case schema.VaultListTool, schema.RequestFromOwnerTool:
		answer, _ := i.owners().vaultTools(call)
		return answer, nil, nil
	case schema.ShareArtifactTool:
		answer, _ := i.owners().shareArtifact(call)
		return answer, nil, nil
	case schema.GoogleConnectTool:
		answer, _ := i.owners().googleConnect(call)
		return answer, nil, nil
	case schema.MCPConnectTool, schema.MCPToolsTool, schema.MCPCallTool:
		return i.owners().remoteTools(ctx, call), nil, nil
	case schema.CalendarAdd:
		return i.look(ctx, call)
	}

	if i.parallel(call) {
		return i.look(ctx, call)
	}

	if i.browser != nil {
		return i.browser.tools.run(ctx, call)
	}

	if schema.Flagged(call.Name, schema.NeedsBrowser) {
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), NoBrowserOpen, 0)
		return toolOutput{Output: NoBrowserOpen}, nil, nil
	}
	return i.look(ctx, call)
}

const NoBrowserOpen = "no browser is open, so there is no page to act on"

func (i *instruments) look(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	output, err := i.set.Call(ctx, call.Name, call.Arguments)
	if err != nil {
		return toolOutput{}, nil, &stepFailure{
			Class: ClassTool, Rule: "tool_failed", Summary: "a tool failed: " + err.Error(),
		}
	}

	via := ""
	if call.Name == schema.Web {
		via = i.set.Web.Name()
	}

	line := i.caller.ToolVia(i.eventIDs, call.Name, argumentsOf(call), output,
		time.Since(started), via)

	if schema.Flagged(call.Name, schema.Trails) {
		i.trail.TouchAll(output, started)
	}
	if call.Name == schema.Open {

		i.derive(parse.Need{
			Domain: parse.AccessDomain(access.HostOf(openedURL(call.Arguments))),
			Class:  parse.AccessRead, Resource: "read as text",
		}, schema.Open)
		output += i.notesOnNewHost(openedURL(call.Arguments))
	}
	return toolOutput{Output: output, Line: line}, nil, nil
}

// bash runs the command as look does, and the pictures its errata calls showed follow
// its output.
func (i *instruments) bash(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	running := &BoxCall{kit: i}
	out, _, failure := i.look(withBoxCall(ctx, running), call)
	if failure != nil {
		return out, nil, failure
	}
	return out, running.items(), nil
}

func (i *instruments) notesOnNewHost(address string) string {
	host := store.NoteHost(address)
	if host == "" || i.runner == nil || i.runner.Store == nil {
		return ""
	}
	if i.notedHosts == nil {
		i.notedHosts = map[string]bool{}
	}
	if i.notedHosts[host] {
		return ""
	}
	i.notedHosts[host] = true

	for _, note := range i.given {
		if note.Host == host {
			return ""
		}
	}
	notes, err := i.runner.Store.NotesFor(host, 0)
	if err != nil || len(notes) == 0 {
		return ""
	}
	var b strings.Builder

	i.runner.handNotes(i.eventIDs, prompts.WriteNotes(&b, notes))
	return "\n\nWhat this agent has found out about " + host + " before:\n" +
		strings.TrimSpace(b.String())
}

func (i *instruments) open(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	address, why, faulted := parse.BrowserOpenURL(call.Arguments)
	if faulted != nil {
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call),
			"refused: "+faulted.Detail, 0)
		return toolOutput{Output: faulted.Detail}, nil, nil
	}
	if reportsNoBrowser() {
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), NoBrowserConfigured, 0)
		return toolOutput{Output: NoBrowserConfigured}, nil, nil
	}
	opening := ""
	if i.browser == nil {
		started := time.Now()
		opened, failure := i.runner.openBrowser(ctx, i.task, i.step, i.caller,
			i.eventIDs, i.secrets, i.trail)
		if failure != nil {
			i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), failure.Summary,
				time.Since(started))
			if opened != nil {
				opened.close(ctx)
			}
			if failure.Rule == RuleNoBrowser {
				_ = i.runner.Store.SetStepMeta(i.step.ID,
					map[string]any{MetaBrowserWanted: string(call.Arguments)})
				return toolOutput{Output: failure.Summary, Parks: failure.Parks}, nil, nil
			}
			return toolOutput{}, nil, failure
		}
		i.browser = opened
		opening = opened.opening
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call),
			fmt.Sprintf("a browser opened in %dms", time.Since(started).Milliseconds()), 0)
	}

	i.derive(parse.Need{
		Domain:   parse.AccessDomain(access.HostOf(address)),
		Class:    parse.AccessRead,
		Resource: firstWords(why, DerivedResource),
	}, schema.BrowserOpenTool)

	output, extra, failure := i.browser.tools.run(ctx, model.FunctionCall{
		ID: call.ID, Name: NavigateTool,
		Arguments: jsonArgs(map[string]any{"url": address}),
	})
	if failure != nil {
		return output, extra, failure
	}
	if opening != "" {
		output.Output = opening + "\n\n" + output.Output
	}
	output.Output += i.notesOnNewHost(address)
	return output, extra, nil
}

const DerivedResource = 160

func (i *instruments) hostHere() string {
	if i.browser == nil {
		return ""
	}
	return access.HostOf(i.browser.tools.where(i.browser.tools.tabs, ""))
}

func (i *instruments) derive(need parse.Need, via string) {
	if strings.TrimSpace(need.Domain) == "" || need.Class == "" {
		return
	}
	if need.Resource == "" {
		need.Resource = string(need.Class)
	}
	declaration := access.Of([]parse.Need{need})
	declaration.Via = via
	_ = i.runner.Store.Append(EventAccessDerived, i.eventIDs, declaration)
}

func firstWords(text string, max int) string {
	return clipRunes(oneLine(text), max)
}

func openedURL(args json.RawMessage) string {
	var in struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(args, &in)
	return strings.TrimSpace(in.URL)
}

const NavigateTool = "browser_navigate"

func (i *instruments) spawn(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	answer := func(out schema.SpawnResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, 0)
		return toolOutput{Output: text}, nil, nil
	}
	if i.runner.Spawn == nil {
		return answer(schema.SpawnResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer})
	}
	args := schema.SpawnCall(call.Arguments)
	if args.Brief == "" {

		return answer(schema.SpawnResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	id, err := i.runner.Spawn.Spawn(ctx, i.task.ID, args.Entry, args.Title, args.Brief)
	if errors.Is(err, ErrEntryNotOpen) {
		return answer(schema.SpawnResult{Status: schema.StatusRefused,
			Reason: schema.ReasonEntryNotOpen, Detail: err.Error()})
	}
	if err != nil {
		return answer(schema.SpawnResult{Status: schema.StatusError, Detail: err.Error()})
	}
	return answer(schema.SpawnResult{Status: schema.StatusOK, Worker: id})
}

const EventWorkerSteered = "worker.steered"

func (i *instruments) ask(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	answer := func(out schema.AskResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, nil, nil
	}
	question := schema.AskCall(call.Arguments)
	if question == "" {
		return answer(schema.AskResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	if i.runner.Spawn == nil {
		return answer(schema.AskResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer})
	}
	decision, came := i.runner.await(ctx, i.step.ID, func() {
		i.runner.Spawn.Asked(i.task.ID, i.step.ID, question)
	})
	switch {
	case !came:
		return answer(schema.AskResult{Status: AskRunStopped})
	case decision.Words == "":
		return answer(schema.AskResult{Status: AskNoAnswer})
	default:
		return answer(schema.AskResult{Status: AskAnswered, Words: decision.Words})
	}
}

const (
	AskAnswered = "answered"
	AskNoAnswer = "no_answer"

	AskRunStopped = "timed_out"
)

func (i *instruments) steer(call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	answer := func(out schema.SteerResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, 0)
		return toolOutput{Output: text}, nil, nil
	}
	args := schema.SteerCall(call.Arguments)
	switch {
	case args.Worker == "", args.Text == "":
		return answer(schema.SteerResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven, Worker: args.Worker})
	case i.runner.Spawn == nil:
		return answer(schema.SteerResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer, Worker: args.Worker})
	}
	said := func(waiting bool) {
		_ = i.runner.Store.Append(EventWorkerSteered, i.eventIDs, map[string]any{
			"worker": args.Worker, "text": args.Text, "waiting": waiting,
		})
	}
	waiting := i.runner.Relay.Waiting(args.Worker)
	if waiting {

		said(true)
		if i.runner.Relay.Deliver(args.Worker, Decision{Words: args.Text}) {
			return answer(schema.SteerResult{Status: SteerCarriedOn, Worker: args.Worker})
		}
	}
	if i.runner.Spawn.Steer(args.Worker, args.Text) {
		if !waiting {
			said(false)
		}
		return answer(schema.SteerResult{Status: SteerNextTurn, Worker: args.Worker})
	}
	return answer(schema.SteerResult{Status: schema.StatusNotFound, Worker: args.Worker})
}

const (
	SteerCarriedOn = "carried_on"
	SteerNextTurn  = "next_turn"
)

func (i *instruments) dismiss(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	answer := func(out schema.DismissResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, 0)
		return toolOutput{Output: text}, nil, nil
	}
	worker := schema.DismissCall(call.Arguments)
	none := schema.DismissResult{Status: schema.StatusRefused,
		Reason: schema.ReasonNoSuchWorker, Worker: worker}
	if worker == "" || i.runner.Spawn == nil {
		return answer(none)
	}
	stopped, err := i.runner.Spawn.Dismiss(ctx, worker)
	if err != nil {
		return answer(schema.DismissResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Worker: worker, Detail: err.Error()})
	}
	if !stopped {
		return answer(none)
	}
	return answer(schema.DismissResult{Status: schema.StatusOK, Worker: worker})
}
