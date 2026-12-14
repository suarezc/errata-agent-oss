package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"errata-agent/internal/access"
	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/vault"
)

const (
	EventSourceAdded = "source.added"
	EventTaskCreated = "task.created"

	EventTaskClosed = "task.closed"

	EventTaskAnswered  = "task.answered"
	EventTaskCancelled = "task.cancelled"
	EventTaskOverLimit = "task.over_limit"

	EventWorkBegun = "work.begun"

	EventPlanMade   = "plan.made"
	EventReplanMade = "replan.made"

	EventPlanAccess        = access.EventPlan
	EventReplanAccessAdded = access.EventReplanAdded
	EventAccessDerived     = access.EventDerived

	EventProposalAccepted   = "proposal.accepted"
	EventProposalAuthorized = "proposal.authorized"
	EventProposalDeclined   = "proposal.declined"
	EventStepResumed        = "step.resumed"

	EventRetryRefused = "retry.refused"

	EventTaskStalledClosed = "task.stalled_closed"
	EventOwnerFlagged      = "owner.flagged"
	EventOwnerUpdated      = "owner.updated"
	EventMemoryAdded       = "memory.added"

	EventMemoryKept      = "memory.kept"
	EventMemoryForgotten = "memory.forgotten"

	EventCredentialDeleted = runner.EventCredentialDeleted
)

type Core struct {
	Store  *store.Store
	Models *model.Registry
	Runner *runner.Runner

	Vault *vault.Vault

	Push notify.Fan

	Now func() time.Time

	WarmLead time.Duration

	window *window

	profile Profile

	mu      sync.Mutex
	running map[string]*sync.Mutex

	live map[string]*window

	parked map[string]*parkedRun

	// judging holds the watches whose verdict step is running. A watch is not
	// fired again until its verdict is in.
	judging map[string]bool

	wait sync.WaitGroup

	// limited holds the tasks a spending limit has stopped, so each is
	// stopped once.
	limited sync.Map

	workers atomic.Int64

	walkMu    sync.Mutex
	walking   bool
	walkedDay string

	closing   chan struct{}
	closeOnce sync.Once
}

func New(s *store.Store, models *model.Registry, pages browser.Provider) *Core {

	push := notify.Fan{Store: s}
	held := vault.New(s)
	c := &Core{
		Store:   s,
		Models:  models,
		Push:    push,
		Vault:   held,
		profile: Owner,
		closing: make(chan struct{}),
		Runner: &runner.Runner{
			Store: s, Models: models,
			Browser: pages, Push: push, Vault: held,
		},
	}

	c.Push.Held = c.holdForMoment
	c.Runner.Push = c.Push

	c.Runner.Progress = c.stepProgress
	c.Runner.Spawn = c
	return c
}

func (c *Core) Reach(channel notify.Channel) {
	c.Push.Channels = append(c.Push.Channels, channel)
	c.Runner.Push = c.Push

	c.Runner.Progress = c.stepProgress
}

func (c *Core) ReapKeptBrowsers(ctx context.Context) {
	c.Runner.ReapEvery(ctx, runner.DefaultReapInterval)
}

func (c *Core) lockFor(taskID string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		c.running = map[string]*sync.Mutex{}
	}
	if lock, ok := c.running[taskID]; ok {
		return lock
	}
	lock := &sync.Mutex{}
	c.running[taskID] = lock
	return lock
}

func (c *Core) Wait() {
	c.closeOnce.Do(func() { close(c.closing) })
	c.wait.Wait()
}

func (c *Core) background() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-c.closing:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

var SourceFormats = []string{".md", ".txt"}

func (c *Core) AddSource(title, filename, body string) (store.Artifact, error) {
	if strings.TrimSpace(title) == "" {
		return store.Artifact{}, errors.New("a source needs a title")
	}
	if strings.TrimSpace(body) == "" {
		return store.Artifact{}, errors.New("a source needs a body")
	}
	if filename != "" && !hasSourceFormat(filename) {
		return store.Artifact{}, fmt.Errorf(
			"%s is not a format this slice reads — %s only", filename,
			strings.Join(SourceFormats, " and "))
	}
	meta := map[string]any{}
	if filename != "" {
		meta["filename"] = filename
	}
	var source store.Artifact
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		source, err = tx.AddArtifact(store.ArtifactInput{
			Kind: store.KindSource, Title: title, Body: body, Meta: meta,
		})
		if err != nil {
			return err
		}
		return tx.Append(EventSourceAdded, store.EventIDs{ArtifactID: source.ID},
			map[string]any{"title": title, "chars": len(body)})
	}); err != nil {
		return store.Artifact{}, err
	}
	return source, nil
}

func openable(a store.Artifact) bool {
	if a.StepID == nil && a.Kind == store.KindAnswer {
		return true
	}
	return store.IsDocument(a)
}

func hasSourceFormat(filename string) bool {
	lower := strings.ToLower(strings.TrimSpace(filename))
	for _, ext := range SourceFormats {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func (c *Core) CreateTaskAt(goal string, constraints store.Constraints,
	sourceIDs []string, notBefore string) (store.Task, error) {
	return c.createTask(goal, constraints, sourceIDs, notBefore, "")
}

func (c *Core) CreateTask(goal string, constraints store.Constraints, sourceIDs []string) (store.Task, error) {
	return c.createTask(goal, constraints, sourceIDs, "", "")
}

func (c *Core) createTask(goal string, constraints store.Constraints,
	sourceIDs []string, notBefore, after string) (store.Task, error) {
	return c.createTaskWith(goal, constraints, sourceIDs, notBefore, after, nil)
}

func (c *Core) createTaskWith(goal string, constraints store.Constraints,
	sourceIDs []string, notBefore, after string, said map[string]any) (store.Task, error) {
	if strings.TrimSpace(goal) == "" {
		return store.Task{}, errors.New("a task needs a goal")
	}
	moment, timed, err := readMoment(notBefore)
	if err != nil {
		return store.Task{}, err
	}
	sources := make([]store.Artifact, 0, len(sourceIDs))
	for _, id := range sourceIDs {
		source, err := c.Store.GetArtifact(id)
		if err != nil {
			return store.Task{}, fmt.Errorf("source %s: %w", id, err)
		}
		if !openable(source) {
			return store.Task{}, fmt.Errorf(
				"%s is a %s with nothing to read — a task is opened over a source or over "+
					"what an earlier task wrote", id, source.Kind)
		}
		sources = append(sources, source)
	}
	in := store.TaskInput{Goal: goal, Constraints: constraints, Status: store.TaskOpen}
	if timed {
		in.NotBefore = moment.UTC().Format(time.RFC3339)
		if moment.After(c.now().Add(c.warmLead())) {
			in.Status = store.TaskScheduled
		}
	}

	if after = strings.TrimSpace(after); after != "" {
		in.AfterTaskID, in.Status = after, store.TaskScheduled
	}
	created := map[string]any{
		"goal": goal, "sources": sourceIDs,
	}
	for key, value := range said {
		created[key] = value
	}
	var task store.Task
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		task, err = tx.AddTask(in)
		if err != nil {
			return err
		}
		for _, source := range sources {
			if _, err := tx.AddArtifact(store.ArtifactInput{
				TaskID: task.ID, EntryID: tx.EntryUnder(task.ID),
				Kind: store.KindSource, Title: source.Title, Body: source.Body,
				Meta: map[string]any{"from": source.ID},
			}); err != nil {
				return err
			}
		}
		if err := tx.Append(EventTaskCreated, store.EventIDs{TaskID: task.ID},
			created); err != nil {
			return err
		}
		if task.Status != store.TaskScheduled {
			return nil
		}
		scheduled := map[string]any{"notBefore": in.NotBefore, "lead": c.warmLead().String()}
		if in.AfterTaskID != "" {
			scheduled["after"] = in.AfterTaskID
		}
		return tx.Append(EventTaskScheduled, store.EventIDs{TaskID: task.ID}, scheduled)
	}); err != nil {
		return store.Task{}, err
	}
	return task, nil
}

func readMoment(notBefore string) (time.Time, bool, error) {
	trimmed := strings.TrimSpace(notBefore)
	if trimmed == "" {
		return time.Time{}, false, nil
	}
	at, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, false, fmt.Errorf(
			"%q is not a time this reads: give it as RFC3339 with an offset, "+
				"like 2026-09-19T20:00:00-04:00", notBefore)
	}
	return at, true, nil
}

func (c *Core) Start(taskID string) {
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		_ = c.Run(context.Background(), taskID)
	}()
}

func (c *Core) Run(ctx context.Context, taskID string) error {

	return c.runSpan(ctx, taskID)
}

func (c *Core) search(seat model.Seat) tools.Search {
	if c.Runner != nil {
		return c.Runner.Search(seat)
	}
	return tools.SeatSearch(tools.ConfiguredIndex(), c.Models, seat)
}

// hosted returns whether the seat's hosted search is on and the domains it
// reaches. Under a profile with WebDomains the search is on only with a
// domain list the provider takes; nil domains search the whole web.
func (c *Core) hosted(seat model.Seat) (bool, []string) {
	if !c.search(seat).Hosted() {
		return false, nil
	}
	if c.profile.WebDomains == nil {
		return true, nil
	}
	if c.Models.DomainFilter(seat) != nil {
		return false, nil
	}
	domains := c.profile.WebDomains()
	return len(domains) > 0, domains
}

func (c *Core) WebName() string {
	return tools.WebName(c.search(model.SeatAgent))
}

// WebStatus is the agent seat's search and the index's outage state.
func (c *Core) WebStatus() map[string]any {
	search := c.search(model.SeatAgent)
	out := map[string]any{"search": tools.WebName(search)}
	if search.Offers() {
		out["index"] = tools.ReadIndexState(c.Store, tools.WebName(search))
	}
	return out
}

const EventWebSearch = "web.search"

func (c *Core) RecordSearch() error {
	seats := map[string]any{}
	named := map[string]model.Seat{"agent": model.SeatAgent, "worker": model.SeatWorker}
	if c.profile.WebDomains != nil {
		named["verdict"] = VerdictSeat
	}
	for name, seat := range named {
		search := c.search(seat)
		one := map[string]any{"search": search.Kind}
		if search.Offers() {
			one["index"] = tools.WebName(search)
		}
		if search.Hosted() && c.profile.WebDomains != nil {
			if err := c.Models.DomainFilter(seat); err != nil {
				one["search"], one["off"] = tools.SearchNone, err.Error()
			}
		}
		seats[name] = one
	}
	return c.Store.Append(EventWebSearch, store.EventIDs{}, seats)
}

const WorkTitle = 60

const MetaRoot = "root"

func (c *Core) beginWork(task store.Task) error {
	return c.Store.Tx(func(tx *store.Store) error {
		if _, err := tx.AddStep(store.StepInput{
			TaskID: task.ID, EntryID: tx.EntryUnder(task.ID), Kind: store.KindLoop,
			Title: clip(oneLine(task.Goal), WorkTitle), Brief: task.Goal,
			Meta: map[string]any{MetaRoot: true},
		}); err != nil {
			return err
		}
		return tx.Append(EventWorkBegun, store.EventIDs{TaskID: task.ID},
			map[string]any{"goal": clip(oneLine(task.Goal), CancelAckGoal)})
	})
}

func (c *Core) settleSpan(task store.Task) {

	fresh, err := c.Store.GetTask(task.ID)
	if err != nil {
		_ = c.Store.Append(EventSpanUnread, store.EventIDs{TaskID: task.ID},
			map[string]any{"reading": "where the span stands", "error": err.Error()})
		return
	}
	task = fresh
	status, _, err := Openness(c.Store, task, c.now())
	if err != nil {

		_ = c.Store.Append(EventSpanUnread, store.EventIDs{TaskID: task.ID},
			map[string]any{"reading": "whether anything is still moving", "error": err.Error()})
		return
	}
	if status != store.TaskClosed {
		return
	}

	c.Runner.CloseKeptForTask(context.Background(), task.ID, runner.ReasonClosed)

	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		c.startAfter(task.ID)
	}()
}

func runnableSteps(steps []store.Step, now time.Time, lead time.Duration) []store.Step {
	finished := map[string]bool{}
	for _, s := range steps {
		switch s.Status {

		case store.StepPending, store.StepClaimed, store.StepWaiting, store.StepParked:
		default:
			finished[s.ID] = true
		}
	}
	out := []store.Step{}
	for _, s := range steps {
		if s.Status != store.StepPending {
			continue
		}
		ready := true
		for _, id := range s.Depends {
			if !finished[id] {
				ready = false
				break
			}
		}
		if ready && !forLater(s, now, lead) {
			out = append(out, s)
		}
	}
	return out
}

func forLater(step store.Step, now time.Time, lead time.Duration) bool {
	if step.Moment == nil || strings.TrimSpace(*step.Moment) == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(*step.Moment))
	if err != nil {
		return false
	}
	if step.Consequential {
		at = at.Add(-lead)
	}
	return at.After(now)
}
