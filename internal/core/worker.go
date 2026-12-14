package core

import (
	"context"
	"errors"
	"fmt"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const LiveWorkers = 4

func (c *Core) Spawn(_ context.Context, taskID, entryID, title, brief string) (string, error) {
	span, err := c.Store.GetTask(taskID)
	if err != nil {
		return "", err
	}
	if entryID != "" {
		entry, open := c.Store.OpenEntryNamed(entryID)
		if !open {
			return "", fmt.Errorf("%s is %w", entryID, runner.ErrEntryNotOpen)
		}
		entryID = entry.ID
	}
	if live := c.liveWorkers(); live >= LiveWorkers {
		return "", fmt.Errorf("%d workers are already running, which is as many as "+
			"this agent runs at once", live)
	}
	step, err := c.spawnWorkerWith(span, entryID, title, brief, nil)
	if err != nil {
		return "", err
	}
	return step.ID, nil
}

func (c *Core) spawnWorker(span store.Task, title, brief string) (store.Step, error) {
	return c.spawnWorkerWith(span, "", title, brief, nil)
}

// spawnWorkerWith stamps the step with entryID, or with the task's one open
// entry where entryID is empty.
func (c *Core) spawnWorkerWith(span store.Task, entryID, title, brief string,
	meta map[string]any) (store.Step, error) {

	stepMeta := map[string]any{runner.MetaSpawned: true}
	for key, value := range meta {
		stepMeta[key] = value
	}
	var step store.Step
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		step, err = tx.AddStep(store.StepInput{
			TaskID: span.ID, EntryID: entryFor(tx, span.ID, entryID),
			Kind: store.KindWorker, Title: title, Brief: brief,
			Meta: stepMeta,
		})
		if err != nil {
			return err
		}
		claimed, err := tx.ClaimStep(step.ID)
		if err != nil {
			return err
		}
		if !claimed {
			return fmt.Errorf("worker %s could not be claimed", step.ID)
		}
		return tx.Append(runner.EventWorkerSpawned,
			store.EventIDs{TaskID: span.ID, StepID: step.ID},
			map[string]any{"title": title, "brief": brief})
	}); err != nil {
		return store.Step{}, err
	}
	c.runWorker(span, step, nil)
	return step, nil
}

func entryFor(tx *store.Store, taskID, named string) string {
	if named != "" {
		return named
	}
	return tx.EntryUnder(taskID)
}

func (c *Core) runWorker(span store.Task, step store.Step, resume *parkedRun) {
	c.wait.Add(1)
	c.workers.Add(1)
	go func() {
		defer c.wait.Done()
		defer c.workers.Add(-1)

		defer func() {
			if panicked := recover(); panicked != nil {
				_ = c.workerFailed(span, step, "the worker stopped on a fault",
					fmt.Sprint(panicked))
				c.Start(span.ID)
			}
		}()
		ctx, cancel := c.background()
		defer cancel()
		c.workerTurns(ctx, span, step, resume)
	}()
}

const EventWorkerMemory = "worker.memory"

// workerMemory is the memory files that best match the task's goal and the
// step's title and brief, whole.
func (c *Core) workerMemory(ctx context.Context, span store.Task, step store.Step) string {
	known := runner.KnownAt(ctx, c.Store, span, step)
	if len(known.Memory) == 0 {
		return ""
	}
	ids, titles, chars := []string{}, []string{}, 0
	for _, file := range known.Memory {
		ids, titles = append(ids, file.ID), append(titles, file.Title)
		chars += len(file.Text)
	}
	_ = c.Store.Append(EventWorkerMemory, store.EventIDs{TaskID: span.ID, StepID: step.ID},
		map[string]any{"ids": ids, "titles": titles, "chars": chars, "left": known.MemoryLeft})
	return prompts.WorkerMemory(known.Memory)
}

const EventWorkerFailed = "worker.failed"

func (c *Core) workerFailed(span store.Task, step store.Step, summary, why string) error {
	return c.Store.Tx(func(tx *store.Store) error {
		if err := tx.Append(EventWorkerFailed,
			store.EventIDs{TaskID: span.ID, StepID: step.ID},
			map[string]any{"error": why}); err != nil {
			return err
		}
		return tx.FinishStep(step.ID, store.StepFailed, summary, "")
	})
}

func (c *Core) liveWorkers() int { return int(c.workers.Load()) }

func (c *Core) workerTurns(ctx context.Context, span store.Task, step store.Step,
	resume *parkedRun) {

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	win := &window{loaded: true, slide: &runner.Window{}}
	items := []model.Item{model.UserItem(prompts.WorkerBrief(span.ID, span.Goal, step.Title, step.Brief))}
	if resume != nil {
		win, items = resume.win, resume.items
	}
	defer c.living(step.ID, win)()
	hosted, domains := c.hosted(model.SeatWorker)
	r := &oneRun{
		core: c, channel: c.loopChannel(), win: win,
		system: prompts.AgentSystem(), stop: stop, worker: true,
		resumed: resume != nil,
		span:    span, step: step,
		caller: &runner.Caller{
			Store: c.Store, Models: c.Models, LogPath: step.LogPath, StepID: step.ID,
			HostedSearch: hosted, WebDomains: domains,
		},
	}
	if err := r.adopt(span); err != nil {

		_ = c.workerFailed(span, step, "the worker could not open its span", err.Error())
		c.appendItem(c.loopChannel(), prompts.LoopHappened(fmt.Sprintf(
			"Worker %s could not open its span and did not run: %s", step.ID, err)), span.Goal)
		c.Start(span.ID)
		return
	}
	defer r.release(ctx)

	r.conv = &runner.Conversation{
		Caller: r.caller, Seat: model.SeatWorker, IDs: r.ids(),
		System: r.system, Tools: r.defs(),
		Items:   items,
		Looking: true,

		Stamped:      c.stampAnswer,
		Before:       r.before,
		OnCall:       r.onCall,
		OnText:       r.onText,
		OnCallFailed: r.onCallFailed,
		Parallel:     r.parallel,
		OnParallel: func(n int) {
			_ = c.Store.Append(runner.EventTurnCalls, r.ids(), map[string]any{"n": n})
		},
		Billed: win.slide.Billed,
	}
	r.conv.Run(ctx)
}

func (c *Core) workerSaid(spanID, stepID, text string, parked bool) {
	block := prompts.WorkerSaid(stepID, c.acts(stepID), text)
	watch := c.watchOf(stepID)
	switch {
	case text == "":
		block = prompts.LoopHappened(fmt.Sprintf(
			"Worker %s ended its run without writing anything. Acts: %d.",
			stepID, c.acts(stepID)))
	case watch.ID != "":
		block = prompts.WatchSaid(stepID, c.acts(stepID), parked, watch.ID, text,
			watch.Prompt)
	case parked:
		block = prompts.WorkerParked(stepID, c.acts(stepID), text)
	}
	c.appendItem(c.loopChannel(), block, c.goalOf(spanID))

	c.Start(spanID)
}

// watchOf is the watch a worker was started for, or an empty wake.
func (c *Core) watchOf(stepID string) store.Wake {
	step, err := c.Store.GetStep(stepID)
	if err != nil {
		return store.Wake{}
	}
	id, _ := step.Meta[store.StepMetaWatch].(string)
	if id == "" {
		return store.Wake{}
	}
	wake, err := c.Store.GetWake(id)
	if err != nil {
		return store.Wake{ID: id}
	}
	return wake
}

func (c *Core) acts(stepID string) int {
	step, err := c.Store.GetStep(stepID)
	if err != nil {
		return 0
	}
	return step.Usage.Acts()
}

func (c *Core) Asked(spanID, workerID, question string) {
	block := prompts.WorkerAsked(workerID, question)
	if question == "" {

		block = prompts.LoopHappened(fmt.Sprintf(
			"Worker %s stopped on a question and wrote none of it.", workerID))
	}
	c.appendItem(c.loopChannel(), block, c.goalOf(spanID))
	c.Start(spanID)
}

func (c *Core) Steer(workerID, text string) bool {
	c.mu.Lock()
	win, running := c.live[workerID]
	c.mu.Unlock()
	if running {
		at := c.now().UTC().Format(turnlog.Stamp)
		win.push(model.UserItem(prompts.LoopSteered(text)).Arrived(at), "")
		return true
	}

	if one, waiting := c.takePark(workerID); waiting {
		return c.resumeParked(one, text)
	}
	return false
}

const EventWorkerDismissed = "worker.dismissed"

const Dismissed = "the worker was dismissed"

func (c *Core) Dismiss(ctx context.Context, workerID string) (bool, error) {
	step, err := c.Store.GetStep(workerID)
	if err != nil {
		return false, nil
	}
	if step.Status != store.StepClaimed && step.Status != store.StepParked {
		return false, nil
	}
	c.dropLive(workerID)
	c.takePark(workerID)
	err = c.Store.Tx(func(tx *store.Store) error {
		landed, err := tx.DismissStep(workerID, Dismissed)
		if err != nil {
			return err
		}
		if !landed {
			return errNotLanded
		}
		return tx.Append(EventWorkerDismissed,
			store.EventIDs{TaskID: step.TaskID, StepID: step.ID},
			map[string]any{"title": step.Title, "was": string(step.Status)})
	})
	if errors.Is(err, errNotLanded) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c.Runner.StopStep(workerID)
	c.Runner.YieldKept(ctx, step, runner.ReasonDismissed, "")
	if step.Status == store.StepParked {
		c.Runner.FreeWorkerBox(ctx, step, "the parked worker was dismissed")
	}
	return true, nil
}

func (c *Core) dropLive(stepID string) {
	c.mu.Lock()
	delete(c.live, stepID)
	c.mu.Unlock()
}

func (c *Core) living(stepID string, win *window) func() {
	c.mu.Lock()
	if c.live == nil {
		c.live = map[string]*window{}
	}
	c.live[stepID] = win
	c.mu.Unlock()
	return func() {
		c.mu.Lock()

		if c.live[stepID] == win {
			delete(c.live, stepID)
		}
		c.mu.Unlock()
	}
}

// Strand destroys the boxes the last process's workers held, lands the steps it
// left claimed, and retires its parks: a park lives in memory, so no steer
// reaches one after a restart.
func (c *Core) Strand() {
	c.Runner.FreeWorkerBoxes(context.Background(), "the server stopped while the worker held it")
	if parked, err := c.Store.ParkedSteps(); err == nil {
		for _, step := range parked {
			c.retire(context.Background(), step, RetiredRestart, true)
		}
	}
	claimed, err := c.Store.ClaimedSteps()
	if err != nil || len(claimed) == 0 {
		return
	}
	spans := map[string]bool{}
	for _, step := range claimed {
		if err := c.Store.Tx(func(tx *store.Store) error {
			if err := tx.StrandStep(step.ID,
				"the server stopped while this was running"); err != nil {
				return err
			}
			return tx.Append(EventWorkerStranded,
				store.EventIDs{TaskID: step.TaskID, StepID: step.ID},
				map[string]any{"title": step.Title, "kind": string(step.Kind)})
		}); err != nil {
			continue
		}
		spans[step.TaskID] = true
	}
	for id := range spans {
		c.Start(id)
	}
}

const EventWorkerStranded = "worker.stranded"
