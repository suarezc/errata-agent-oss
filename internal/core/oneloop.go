package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const (
	EventLoopQueued = "loop.queued"

	EventLoopSaid = "loop.said"

	EventLoopFollowed = "loop.followed"

	EventLoopFlooded = "loop.flooded"

	EventRunEndedSilent = "run.ended_silent"
	// EventRunEndedUntold is a run whose last reply was text after it told
	// nothing: the text is kept and reaches no one.
	EventRunEndedUntold = "run.ended_untold"
)

const ClosedByLoop = "loop"

const CallFailedSay = "I could not get that far: "

const InboundLoop = "loop"

type window struct {
	running sync.Mutex

	mu sync.Mutex

	items []model.Item

	pending []model.Item

	span string

	working string

	loaded bool

	// rebook is set when the window read back at start carried the ledger
	// block, which the read drops as stale; the next run writes a fresh one.
	rebook bool

	channel string

	// pendingGoal is the goal of the latest pending input that has one. drain
	// clears it, so a run never opens a task on an input an earlier run read.
	pendingGoal string

	slide *runner.Window
}

func (w *window) goal() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pendingGoal
}

func (c *Core) win(channel string) *window {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.window == nil {
		c.window = &window{}
	}
	w := c.window
	if !w.loaded {
		w.loaded = true
		w.channel = channel
		w.slide = &runner.Window{}
		stored, found, err := c.Store.LoadWindow(channel)
		if err != nil || !found {
			return w
		}
		var items []model.Item
		if json.Unmarshal([]byte(stored.Items), &items) == nil {

			w.rebook = len(withoutBooks(items)) < len(items)
			w.items = withoutState(items)
		}
		w.slide.SetMemo(stored.Memo, stored.Generation)
	}
	return w
}

func (w *window) takeRebook() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	rebook := w.rebook
	w.rebook = false
	return rebook
}

func (c *Core) keep(channel string, items []model.Item, w *runner.Window) {
	raw, err := json.Marshal(items)
	if err != nil {
		return
	}
	memo, generation := "", 0
	if w != nil {
		memo, generation = w.Memo()
	}
	_ = c.Store.SaveWindow(channel, store.Window{
		Items: string(raw), Memo: memo, Generation: generation})
}

func (w *window) push(item model.Item, goal string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, item)
	if goal = strings.TrimSpace(goal); goal != "" {
		w.pendingGoal = goal
	}
}

func (w *window) drain() []model.Item {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.pending
	w.pending = nil
	w.pendingGoal = ""
	return out
}

func (c *Core) inboundLoop(ctx context.Context, door, text string, under Under) (Inbound, error) {

	channel := c.loopChannel()
	w := c.win(channel)
	c.enqueue(door, text, under, w)
	if !w.running.TryLock() {

		_ = c.Store.Append(EventLoopQueued, store.EventIDs{TaskID: w.currentSpan()},
			map[string]any{"chars": len([]rune(text))})
		return Inbound{Things: []Applied{{N: 1, Kind: InboundLoop, TaskID: w.currentSpan()}}}, nil
	}
	span := c.runs(ctx, channel, store.Task{})
	return Inbound{Things: []Applied{{N: 1, Kind: InboundLoop, TaskID: span}}}, nil
}

// enqueue records a message and puts it in the window's pending items.
func (c *Core) enqueue(door, text string, under Under, w *window) {
	channel := c.loopChannel()
	arrived := c.keptArrivals(door, w.currentSpan(), under.Arrived)
	c.heard(door, text, w.currentSpan(), under, arrived)

	on := ""
	if c.Push.Carries(door) {
		on = door
	}
	message := prompts.LoopMessage(text, under.TaskID, on, c.ownerZone(), c.now())
	if len(arrived) > 0 {
		c.appendArrivals(channel, message, arrived, text)
	} else {
		c.appendItem(channel, message, text)
	}
}

func (c *Core) heard(door, text, span string, under Under, arrived []keptArrival) int64 {
	if strings.TrimSpace(door) == "" {
		door = c.loopChannel()
	}
	taskID := strings.TrimSpace(under.TaskID)
	if taskID == "" {
		taskID = span
	}
	payload := map[string]any{
		"channel": door, "kind": InboundLoop, "kinds": []string{InboundLoop},
		"text": notify.Snippet(text),
	}
	if taskID != "" {
		payload["taskId"] = taskID
	}
	if under.SID != "" {
		payload["sid"] = under.SID
	}

	artifacts := make([]string, 0, len(arrived))
	if len(arrived) > 0 {
		kinds := make([]string, 0, len(arrived))
		for _, one := range arrived {
			kinds = append(kinds, one.Kind)
			if one.ArtifactID != "" {
				artifacts = append(artifacts, one.ArtifactID)
			}
		}
		payload["pictures"] = len(arrived)
		payload["pictureTypes"] = kinds
		payload["pictureArtifacts"] = artifacts
		payload["arrived"] = arrivedRows(arrived)
	}
	if !under.Empty() {
		payload["under"] = under
	}

	event, err := c.Store.AppendMessage(notify.EventInbound, store.EventIDs{TaskID: taskID},
		payload, store.MessageInput{
			Channel: door, Author: store.AuthorOwner, Body: text, Pictures: artifacts,
			At: store.Stamp(c.now()), TaskID: taskID, Origin: store.OriginLive,
		})
	if err != nil {
		return 0
	}
	return event
}

func (c *Core) nudge(ctx context.Context) {
	w := c.win(c.loopChannel())
	if !w.running.TryLock() {
		return
	}
	c.runs(ctx, c.loopChannel(), store.Task{})
}

func (c *Core) goalOf(taskID string) string {
	if strings.TrimSpace(taskID) == "" {
		return ""
	}
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return ""
	}
	return task.Goal
}

func (w *window) currentSpan() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.span
}

func (w *window) workingSpan() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.working
}

func (c *Core) runSpan(ctx context.Context, taskID string) error {
	if strings.TrimSpace(taskID) == "" {

		c.nudge(ctx)
		return nil
	}
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return err
	}

	if task.Status == store.TaskCancelled || task.Status == store.TaskCancelling {
		return nil
	}
	channel := c.loopChannel()
	w := c.win(channel)

	w.running.Lock()
	_, found, err := c.rootStep(task.ID)
	if err != nil {
		w.running.Unlock()
		return err
	}
	if !found {

		c.appendItem(channel, prompts.LoopAsk(task.Goal, c.ownerZone(), c.now()), task.Goal)
	} else if !w.waiting() {

		w.running.Unlock()
		return nil
	}
	c.runs(ctx, channel, task)
	return nil
}

func (w *window) waiting() bool { return w.waitingCount() > 0 }

func (w *window) waitingCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.pending)
}

const runsAtOnce = 8

var atRelease func()

func (c *Core) runs(ctx context.Context, channel string, span store.Task) string {
	w := c.win(channel)
	held := true
	unlock := func() {
		if held {
			held = false
			w.running.Unlock()
		}
	}
	defer unlock()

	run := 1
	handedOn := func() bool { return run < runsAtOnce && w.waiting() }

	first := c.turns(ctx, channel, span, handedOn)
	last := first
	for taken := 1; ; taken++ {
		if !w.waiting() {
			if atRelease != nil {
				atRelease()
			}
			unlock()

			if !w.waiting() || !w.running.TryLock() {
				return first
			}
			held = true
		}
		if taken >= runsAtOnce {
			_ = c.Store.Append(EventLoopFlooded, store.EventIDs{TaskID: last},
				map[string]any{"runs": taken, "waiting": w.waitingCount()})
			return first
		}
		_ = c.Store.Append(EventLoopFollowed, store.EventIDs{TaskID: last},
			map[string]any{"items": w.waitingCount(), "run": taken})
		run = taken + 1

		carry, _ := c.joins(last)
		last = c.turns(ctx, channel, carry, handedOn)
	}
}

func (c *Core) loopChannel() string { return "loop" }

func (c *Core) appendItem(channel, text string, goal string) {

	at := c.now().UTC().Format(turnlog.Stamp)
	c.win(channel).push(model.UserItem(text).Arrived(at), goal)
	c.appendTurn(channel, turnlog.Turn{
		At: at, Kind: turnlog.KindItem, Seat: turnlog.SeatAgent, ToolOutput: text,
	})
}

func (c *Core) appendTurn(channel string, turn turnlog.Turn) {
	path := turnlog.ChannelPath(channel)
	written, err := turnlog.Appended(c.Store.DataDir(), path, turn)
	if err != nil {
		return
	}
	c.Store.IndexTurnOrEvent(path, written, store.EventIDs{})
}

func (c *Core) appendArrivals(channel, text string, arrived []keptArrival, goal string) {
	at := c.now().UTC().Format(turnlog.Stamp)
	w := c.win(channel)
	for index, one := range arrived {
		words := ""
		if index == 0 {
			words = text
		}
		if one.Shown {
			w.push(model.ImageItem(words, one.Base64, one.MIME, one.Path).Arrived(at),
				goal)
			c.appendTurn(channel, turnlog.Turn{
				At: at, Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
				ToolOutput: words, Screenshot: one.Path,
			})
			continue
		}
		said := strings.TrimSpace(words + "\n" + arrivedLine(one))
		w.push(model.UserItem(said).Arrived(at), goal)
		c.appendTurn(channel, turnlog.Turn{
			At: at, Kind: turnlog.KindItem, Seat: turnlog.SeatAgent, ToolOutput: said,
		})
	}
}

func arrivedLine(one keptArrival) string {
	kind := one.Kind
	if kind == "" {
		kind = "unknown"
	}
	if one.Wound != "" {
		return fmt.Sprintf("<arrived kind=%q wound=%q/>", kind, one.Wound)
	}
	if one.Unreadable != "" {
		return fmt.Sprintf("<arrived kind=%q bytes=\"%d\" artifact=%q unreadable=%q/>",
			kind, one.Bytes, one.ArtifactID, one.Unreadable)
	}
	return fmt.Sprintf("<arrived kind=%q bytes=\"%d\" artifact=%q/>",
		kind, one.Bytes, one.ArtifactID)
}

func arrivedRows(arrived []keptArrival) []map[string]any {
	rows := make([]map[string]any, 0, len(arrived))
	for _, one := range arrived {
		row := map[string]any{"kind": one.Kind, "bytes": one.Bytes, "shown": one.Shown}
		if one.ArtifactID != "" {
			row["artifact"] = one.ArtifactID
		}
		if one.Wound != "" {
			row["wound"] = one.Wound
		}
		if one.Unreadable != "" {
			row["unreadable"] = one.Unreadable
		}
		rows = append(rows, row)
	}
	return rows
}

type oneRun struct {
	core    *Core
	channel string
	win     *window
	conv    *runner.Conversation
	caller  *runner.Caller
	hands   *runner.Hands
	system  string

	span store.Task
	step store.Step

	said string

	stop context.CancelFunc

	fault *runner.ToolFault

	worker bool

	resumed bool

	parked bool

	goal string

	handedOn func() bool
}

func (c *Core) turns(ctx context.Context, channel string, span store.Task,
	handedOn func() bool) string {
	hosted, domains := c.hosted(model.SeatAgent)
	system := c.profile.System
	if c.profile.SearchSystem != nil {
		system = func() string { return c.profile.SearchSystem(hosted) }
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	w := c.win(channel)
	r := &oneRun{
		core: c, channel: channel, win: w, system: system(),
		stop: stop, goal: w.goal(), handedOn: handedOn,
		caller: &runner.Caller{
			Store: c.Store, Models: c.Models, LogPath: turnlog.ChannelPath(channel),
			HostedSearch: hosted, WebDomains: domains,

			LogSeat: turnlog.SeatAgent,
		},
	}
	if strings.TrimSpace(span.ID) != "" {

		if err := r.join(span, "handed"); err != nil {
			return ""
		}
	}
	defer r.release(ctx)

	r.conv = &runner.Conversation{
		Caller: r.caller, Seat: model.SeatAgent, IDs: r.ids(),
		System: r.system, Tools: r.defs(), Items: w.items,
		Looking: true,

		Stamped: c.stampAnswer,

		Before:       r.before,
		Composing:    r.composing,
		OnCall:       r.onCall,
		OnText:       r.onText,
		OnCallFailed: r.onCallFailed,
		Parallel:     r.parallel,
		OnParallel: func(n int) {
			_ = c.Store.Append(runner.EventTurnCalls, r.ids(), map[string]any{"n": n})
		},
		Billed: w.slide.Billed,
	}
	r.conv.Run(ctx)
	w.mu.Lock()
	w.items = r.conv.Items
	w.mu.Unlock()
	c.keep(channel, r.conv.Items, w.slide)
	return r.span.ID
}

func (r *oneRun) composing(ctx context.Context, writing bool, why string) {
	if r.worker {
		return
	}
	r.core.Push.Compose(ctx, writing, why)
}

func (r *oneRun) ids() store.EventIDs {
	return store.EventIDs{TaskID: r.span.ID, StepID: r.step.ID}
}

func (r *oneRun) before(ctx context.Context, turn int) runner.Done {
	if r.core.overLimit(r.span.ID) {
		return runner.Stop
	}

	r.conv.Items = append(r.conv.Items, r.win.drain()...)
	if turn == 0 && !r.resumed {

		if r.worker {
			if known := r.core.workerKnown(); known != "" {
				r.conv.Items = append(r.conv.Items, model.UserItem(known))
			}
			if memory := r.core.workerMemory(ctx, r.span, r.step); memory != "" {
				r.conv.Items = append(r.conv.Items, model.UserItem(memory))
			}
		}

		if notes := r.siteNotes(); notes != "" {
			r.conv.Items = append(r.conv.Items, model.UserItem(notes))
		}
	}

	if !r.worker && turn == 0 {
		r.refold()
		if r.win.takeRebook() {
			r.books()
		}
	}
	r.conv.Tools = r.defs()

	r.recordTools()
	r.conv.IDs = r.ids()
	r.squash()
	// The stored window is the main conversation, which a restart reloads; a
	// worker's turns live in its own window and its turn log.
	if !r.worker {
		r.core.keep(r.channel, r.conv.Items, r.win.slide)
	}
	if turn == 0 && r.resumed && r.worker {
		return r.openAgain(ctx)
	}
	return runner.Go
}

// openAgain repeats the browser_open of a worker parked because no browser
// came free, when it is steered.
func (r *oneRun) openAgain(ctx context.Context) runner.Done {
	wanted, parked := runner.Wanted(r.step)
	if !parked {
		return runner.Go
	}
	return r.conv.Call(ctx, model.FunctionCall{
		ID:   fmt.Sprintf("call_browser_again_%s_%d", r.step.ID, runner.BrowserMisses(r.step)),
		Name: schema.BrowserOpenTool, Arguments: wanted,
	})
}

func (r *oneRun) refold() {
	r.conv.System = r.core.fold(r.system)
}

func (r *oneRun) squash() {
	if done, ok := r.win.slide.Take(); ok {
		before := runner.WindowTokens(r.conv.Items)
		r.conv.Items = runner.Apply(r.conv.Items, done)
		_ = r.core.Store.Append(runner.EventWindowSquashed, r.ids(), map[string]any{
			"generation": done.Frozen.Generation + 1,
			"items":      len(done.Frozen.Items),
			"before":     before,
			"after":      runner.WindowTokens(r.conv.Items),
			"budget":     done.Frozen.Budget,
		})

		if !r.worker {
			r.refold()
			r.books()
		}
	}
	frozen, ok := r.win.slide.Begin(r.conv.Items)
	if !ok {
		return
	}
	_ = r.core.Store.Append(runner.EventWindowFreezing, r.ids(), map[string]any{
		"generation": frozen.Generation, "cutoff": frozen.Cutoff,
		"items": len(frozen.Items), "before": frozen.Before,
		"budget": frozen.Budget, "billed": frozen.Billed,
	})
	r.core.compose(r.channel, r.win, frozen)
}

func (r *oneRun) recordTools() {
	if strings.TrimSpace(r.span.ID) == "" || strings.TrimSpace(r.step.ID) == "" {
		return
	}
	hash, err := turnlog.WriteTools(r.core.Store.DataDir(), r.span.ID, r.step.ID, r.conv.Tools)
	if err == nil {
		r.caller.ToolsHash = hash
	}
}

func (r *oneRun) defs() []model.ToolDef {
	if r.hands != nil {
		return r.hands.Defs()
	}
	if r.core.Runner != nil {
		return r.core.Runner.Defs(r.seat())
	}
	return runner.SeatDefs(r.seat())
}

func (r *oneRun) seat() schema.Seat {
	if r.worker {
		return schema.Worker
	}
	return schema.Agent
}

func (r *oneRun) parallel(call model.FunctionCall) bool {
	return r.hands != nil && r.hands.Parallel(call)
}

func (r *oneRun) onCallFailed(ctx context.Context, err error) runner.Done {
	if r.worker {

		class, rule, _ := runner.CallFailure(ctx, err)
		r.fault = &runner.ToolFault{Class: class, Rule: rule,
			Summary: "the worker's model call would not come back: " + err.Error()}
	}
	r.failed(CallFailedSay + err.Error())
	return runner.Stop
}

func (r *oneRun) onCall(ctx context.Context, call model.FunctionCall) (runner.Answer, runner.Done) {

	if r.hands == nil {
		if err := r.enter("call"); err != nil {
			return runner.Answer{Output: "nothing could be opened to work in: " +
				err.Error()}, runner.Go
		}
	}
	answer, extra, err := r.act(ctx, call)
	if err != nil {

		var fault *runner.ToolFault
		if errors.As(err, &fault) {
			r.fault = fault
		}
		r.failed("A tool this run needed would not run: " + err.Error())
		return runner.Answer{}, runner.Stop
	}
	if answer.Asked != "" {

		r.say(answer.Asked)
		return runner.Answer{}, runner.Stop
	}
	if answer.Parks != "" {
		r.ended(answer.Parks)
		return runner.Answer{Output: answer.Output, Recorded: answer.Recorded}, runner.Stop
	}
	return runner.Answer{Output: answer.Output, Recorded: answer.Recorded, Extra: extra,
		Line: answer.Line}, runner.Go
}

func (r *oneRun) act(ctx context.Context, call model.FunctionCall) (runner.Answer, []model.Item, error) {
	if set := r.core.Runner.Toolset; set != nil {
		if !r.core.Runner.Offers(r.seat(), call.Name) {
			return runner.Answer{Output: noSuchCall()}, nil, nil
		}
		if out, handled := set.Run(ctx, r.seat(), call); handled {
			r.caller.Tool(r.ids(), call.Name, recordedArguments(call), out, 0)
			return runner.Answer{Output: out}, nil, nil
		}
	}
	switch call.Name {
	case schema.TellTool:

		for _, one := range schema.TellCall(call.Arguments).Messages {
			if one.Text != "" {
				r.said = one.Text
			}
		}
	case schema.RevokeSession, schema.LoginCode:
		if !schema.Seats(r.seat(), call.Name) {
			break
		}
		out := r.own(ctx, call)
		r.caller.Tool(r.ids(), call.Name, recordedArguments(call), out, 0)
		return runner.Answer{Output: out}, nil, nil
	case schema.OweTool, schema.SettleTool, schema.WakeTool, schema.UnwakeTool, schema.FeedbackTool:

		if !schema.Seats(r.seat(), call.Name) {
			break
		}
		out := r.own(ctx, call)
		r.caller.Tool(r.ids(), call.Name, recordedArguments(call), out, 0)
		return runner.Answer{Output: out}, nil, nil
	}
	return r.hands.Run(ctx, call)
}

func recordedArguments(call model.FunctionCall) string {
	if recorded := prompts.RecordedArguments(call); recorded != "" {
		return recorded
	}
	if len(call.Arguments) == 0 {
		return "{}"
	}
	return string(call.Arguments)
}

func (r *oneRun) own(ctx context.Context, call model.FunctionCall) string {
	c := r.core
	switch call.Name {
	case schema.RevokeSession:
		return schema.Answer(tools.RevokeSessionCall(c.Store))
	case schema.LoginCode:
		return schema.Answer(tools.LoginCodeCall(c.Store))
	case schema.OweTool:
		return schema.Answer(c.owe(schema.OweCall(call.Arguments), r.span.ID))
	case schema.SettleTool:
		return schema.Answer(c.settleEntry(schema.SettleCall(call.Arguments)))
	case schema.WakeTool:
		return schema.Answer(c.setWake(schema.WakeCall(call.Arguments)))
	case schema.UnwakeTool:
		return schema.Answer(c.endWake(schema.UnwakeCall(call.Arguments)))
	case schema.FeedbackTool:
		return schema.Answer(c.fileFeedback(schema.FeedbackCall(call.Arguments), r.ids()))
	}
	return noSuchCall()
}

func noSuchCall() string {
	return schema.Answer(struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}{schema.StatusRefused, "no_such_call"})
}

const SpanWithoutWords = "what this conversation was doing"

const EventLoopJoined = "loop.joined"

func (r *oneRun) enter(why string) error {
	if task, ok := r.core.joins(r.win.workingSpan()); ok {
		return r.join(task, "conversation")
	}
	if task, ok := r.core.joins(r.core.Store.SpanOwed()); ok {
		return r.join(task, "ledger")
	}
	return r.open(why)
}

func (c *Core) joins(spanID string) (store.Task, bool) {
	spanID = strings.TrimSpace(spanID)
	if spanID == "" {
		return store.Task{}, false
	}
	task, err := c.Store.GetTask(spanID)
	if err != nil {
		return store.Task{}, false
	}
	status, err := c.openness(task)
	if err != nil || status != store.TaskOpen {
		return store.Task{}, false
	}
	return task, true
}

func (r *oneRun) join(task store.Task, how string) error {
	if err := r.adopt(task); err != nil {
		return err
	}
	_ = r.core.Store.Append(EventLoopJoined, r.ids(), map[string]any{"how": how})
	return nil
}

func (r *oneRun) open(why string) error {
	goal := r.goal
	if goal == "" {
		goal = SpanWithoutWords
	}
	task, err := r.core.createTaskWith(goal, store.Constraints{}, nil, "", "",
		map[string]any{"by": ClosedByLoop, "on": why})
	if err != nil {
		return err
	}
	return r.adopt(task)
}

func (r *oneRun) adopt(task store.Task) error {
	step := r.step

	if !r.worker {
		found, err := r.core.spanStep(task)
		if err != nil {
			return err
		}
		step = found
	}
	r.span, r.step = task, step

	if !r.worker && r.caller != nil && r.caller.LogPath != "" && step.LogPath != r.caller.LogPath {
		if err := r.core.Store.SetStepLog(step.ID, r.caller.LogPath); err == nil {
			step.LogPath = r.caller.LogPath
			r.step = step
		}
	}
	if r.stop != nil {
		r.core.Runner.Hold(task.ID, step.ID, r.stop)
	}

	r.caller.OnStep(step.ID)

	r.caller.Secrets = r.core.Runner.SecretsFor(step.ID)
	r.win.mu.Lock()
	r.win.span = task.ID
	if !r.worker {

		r.win.working = task.ID
	}
	r.win.mu.Unlock()
	r.hands = r.core.Runner.OpenHands(task, step, r.caller,
		r.core.Runner.ToolSet(task.ID, step.ID), r.core.Runner.SecretsFor(step.ID), r.system,
		r.seat())

	if r.worker {
		r.hands.InChannel(runner.WorkerChannel(r.step.ID))
	} else {
		r.hands.InChannel(r.channel)
	}
	if r.conv != nil {
		r.conv.IDs = r.ids()
	}
	return nil
}

func (c *Core) spanStep(task store.Task) (store.Step, error) {
	step, found, err := c.rootStep(task.ID)
	if err != nil {
		return store.Step{}, err
	}
	if !found {
		if err := c.beginWork(task); err != nil {
			return store.Step{}, err
		}
		if step, found, err = c.rootStep(task.ID); err != nil || !found {
			return store.Step{}, errors.New("the span opened no step to run in")
		}
	}
	switch step.Status {
	case store.StepClaimed:
	case store.StepPending:
		_, _ = c.Store.ClaimStep(step.ID)
	default:
		if reopened, _ := c.Store.ReopenStep(step.ID, step.Status); reopened {
			_, _ = c.Store.ClaimStep(step.ID)
		}
	}
	if fresh, err := c.Store.GetStep(step.ID); err == nil {
		return fresh, nil
	}
	return step, nil
}

func (c *Core) rootStep(taskID string) (store.Step, bool, error) {
	steps, err := c.Store.ListSteps(taskID)
	if err != nil {
		return store.Step{}, false, err
	}
	for _, step := range steps {
		if root, _ := step.Meta[MetaRoot].(bool); root {
			return step, true, nil
		}
	}
	return store.Step{}, false, nil
}

func (r *oneRun) land() {
	if r.hands == nil || strings.TrimSpace(r.step.ID) == "" {
		return
	}
	if fresh, err := r.core.Store.GetStep(r.step.ID); err == nil && fresh.FinishedAt != nil {
		return
	}
	open, err := r.core.taskStillOpen(r.span.ID)
	if err != nil {
		r.unread("whether the span is still open", err)
		return
	}
	if !open {

		if r.core.taskCancelled(r.span.ID) {
			_ = r.core.Store.SetStepMeta(r.step.ID, map[string]any{
				"failureClass": runner.ClassCancelled, "failureRule": "task_not_open",
			})
			_ = r.core.Store.FinishStep(r.step.ID, store.StepFailed,
				clip(oneLine(r.said), WorkTitle),
				"the span was cancelled while this run was going")
			return
		}
		_ = r.core.Store.FinishStep(r.step.ID, store.StepDone,
			clip(oneLine(r.said), WorkTitle), "")
		return
	}
	summary := clip(oneLine(r.said), WorkTitle)
	if r.fault != nil {

		_ = r.core.Store.SetStepMeta(r.step.ID, map[string]any{
			"failureClass": r.fault.Class, "failureRule": r.fault.Rule,
		})
		_ = r.core.Store.FinishStep(r.step.ID, store.StepFailed, r.fault.Summary,
			runner.Detail(r.fault.Class, r.fault.Rule))
		return
	}
	if r.handedOn != nil && r.handedOn() {

		return
	}
	parks, err := r.parks()
	if err != nil {
		r.unread("whether this worker parked", err)
		return
	}
	if parks {

		if parked, _ := r.core.Store.ParkStep(r.step.ID, summary, r.core.now()); parked {
			r.parked = true
			return
		}
	}
	_ = r.core.Store.FinishStep(r.step.ID, store.StepDone, summary, "")
	if r.worker {

		return
	}

	r.core.settleSpan(r.span)
}

const EventSpanUnread = "span.unread"

func (r *oneRun) unread(reading string, err error) {
	_ = r.core.Store.Append(EventSpanUnread, r.ids(),
		map[string]any{"reading": reading, "error": err.Error()})
}

func (r *oneRun) parks() (bool, error) {
	if !r.worker || r.fault != nil || strings.TrimSpace(r.step.ID) == "" {
		return false, nil
	}
	open, err := r.core.taskStillOpen(r.span.ID)
	if err != nil || !open {
		return false, err
	}
	return true, nil
}

func (r *oneRun) release(ctx context.Context) {
	if r.hands == nil {
		return
	}
	r.core.Runner.Release(r.step.ID)
	r.land()
	if r.parked {

		r.hands.Park()
	}
	r.hands.Close(context.WithoutCancel(ctx))
	r.core.Runner.ForgetSecrets(r.step.ID)
	r.win.mu.Lock()
	r.win.span = ""
	r.win.mu.Unlock()
	if r.worker {
		if r.parked {

			r.core.parkRun(r)
		} else {
			r.core.Runner.FreeWorkerBox(ctx, r.step, "the worker ended")
		}

		r.core.Start(r.span.ID)
	}
}

func (r *oneRun) onText(_ context.Context, out model.ModelOutput) runner.Done {
	if strings.TrimSpace(out.Text) == "" {

		_ = r.core.Store.Append(EventRunEndedSilent, r.ids(),
			map[string]any{"worker": r.worker, "acts": r.core.acts(r.step.ID)})
		if r.worker {
			r.core.workerSaid(r.span.ID, r.step.ID, "", false)
		}
		return runner.Stop
	}
	if !r.worker && r.said == "" {
		_ = r.core.Store.Append(EventRunEndedUntold, r.ids(),
			map[string]any{"chars": len([]rune(strings.TrimSpace(out.Text)))})
	}
	r.ended(out.Text)
	return runner.Stop
}

func (r *oneRun) say(text string) { r.wrote(text, true) }

func (r *oneRun) ended(text string) { r.wrote(text, false) }

// failed says what stopped the run where the profile tells failures, and
// otherwise only records it.
func (r *oneRun) failed(text string) {
	r.wrote(text, r.worker || r.core.profile.TellsFailures)
}

func (r *oneRun) wrote(text string, toOwner bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if r.hands == nil {
		if err := r.enter("text"); err != nil {
			return
		}
	}
	body := r.hands.Scrub(text)

	kind := store.KindDigest
	if !r.worker && toOwner {
		kind = store.KindAnswer
	}
	parked, acts := false, 0
	if r.worker {
		var err error
		parked, err = r.parks()
		if err != nil {

			r.unread("whether this worker parked", err)
		}
		acts = r.core.acts(r.step.ID)
	}
	artifact, err := r.hands.ToldThen(kind, clip(oneLine(body), WorkTitle), body,
		func(tx *store.Store, artifact store.Artifact) error {
			ids := store.EventIDs{TaskID: r.span.ID, StepID: r.step.ID, ArtifactID: artifact.ID}
			if r.worker {
				return tx.Append(EventWorkerParked, ids, map[string]any{
					"artifact": artifact.ID, "chars": len([]rune(body)),
					"acts": acts, "parked": parked,
				})
			}
			return tx.Append(EventLoopSaid, ids, map[string]any{
				"artifact": artifact.ID, "chars": len([]rune(body)), "sent": toOwner,
			})
		})
	if err != nil {
		_ = r.core.Store.Append(EventLoopSaid, r.ids(),
			map[string]any{"error": err.Error(), "chars": len([]rune(body))})
		return
	}
	r.said = body
	if r.worker {
		r.core.workerSaid(r.span.ID, r.step.ID, body, parked)
		return
	}
	if !toOwner {
		return
	}

	err = r.core.Push.Said(notify.Message(r.span.ID, body))

	if err != nil {
		_ = r.core.Store.SetArtifactMeta(artifact.ID,
			map[string]any{store.MetaUndelivered: true})
	}
}

func (c *Core) stateBlock() string {
	state, err := c.State()
	if err != nil {
		return ""
	}
	return LoopState(state)
}

func (c *Core) fold(system string) string {
	state, err := c.State()
	if err != nil {
		return system
	}
	blocks := LoopState(state)
	if blocks == "" {
		return system
	}
	return strings.TrimRight(system, "\n") + "\n\n" + blocks
}

func (c *Core) stampAnswer(output string) string {
	return prompts.LoopAnswer(output, c.ownerZone(), c.now())
}

func (c *Core) workerKnown() string {
	state, err := c.State()
	if err != nil {
		return ""
	}
	return WorkerKnown(state)
}

func (r *oneRun) books() {
	rows, loose, err := tools.Books(r.core.Store)
	if err != nil {
		return
	}
	r.conv.Items = append(withoutBooks(r.conv.Items),
		model.UserItem(LedgerBlock(rows, loose)))
}

func withoutBooks(items []model.Item) []model.Item {
	out := make([]model.Item, 0, len(items))
	for _, item := range items {
		if runner.IsStateBlock(item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func withoutState(items []model.Item) []model.Item {
	out := make([]model.Item, 0, len(items))
	for _, item := range items {
		if runner.IsStateBlock(item) || runner.IsClockBlock(item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (c *Core) Read(text string) { c.ReadFrom(c.loopChannel(), text, Under{}) }

func (c *Core) ReadFrom(door, text string, under Under) {
	c.Reads(func(ctx context.Context) {
		_, _ = c.InboundFrom(ctx, door, text, under)
	})
}

func (c *Core) Reads(read func(context.Context)) {
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		read(context.Background())
	}()
}

func (c *Core) taskCancelled(taskID string) bool {
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return false
	}
	return task.Status == store.TaskCancelled || task.Status == store.TaskCancelling
}

func (r *oneRun) siteNotes() string {
	notes := runner.NotesFor(r.core.Store,
		store.Task{ID: r.span.ID, Goal: r.goal}, r.step, nil)
	if len(notes) == 0 {
		return ""
	}
	var b strings.Builder
	prompts.WriteNotes(&b, notes)
	hosts, seen := []string{}, map[string]bool{}
	for _, note := range notes {
		if !seen[note.Host] {
			seen[note.Host] = true
			hosts = append(hosts, note.Host)
		}
	}
	_ = r.core.Store.Append(runner.EventSiteNotesHanded, r.ids(),
		map[string]any{"hosts": hosts, "count": len(notes)})
	return b.String()
}
