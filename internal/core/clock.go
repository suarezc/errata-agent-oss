package core

import (
	"context"
	"os"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const EnvWarmLead = "ERRATA_AGENT_WARM_LEAD"

const (
	DefaultWarmLead = 5 * time.Minute

	DefaultTickInterval = 15 * time.Second
)

const (
	EventTaskScheduled = "task.scheduled"

	EventTaskStarted = "task.started"

	EventStepDue = "step.due"
)

func (c *Core) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Core) warmLead() time.Duration {
	if c.WarmLead > 0 {
		return c.WarmLead
	}
	if raw := strings.TrimSpace(os.Getenv(EnvWarmLead)); raw != "" {
		if lead, err := time.ParseDuration(raw); err == nil && lead > 0 {
			return lead
		}
	}
	return DefaultWarmLead
}

func (c *Core) Tick(ctx context.Context, now time.Time) {
	c.startDueSteps(ctx, now)
	c.startDue(ctx, now)

	c.deliverHeld()
	c.fireDueWakes(ctx, now)
	c.sweepAfter()
	c.releaseHeld(now)

	c.expireParks(ctx, now)

	c.walkOnNewDay(ctx, now)

	c.Store.NudgeVectors()
}

func (c *Core) TickEvery(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = DefaultTickInterval
	}
	c.CatchUp(ctx, c.now())
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.Tick(ctx, c.now())
		}
	}
}

func (c *Core) startDue(ctx context.Context, now time.Time) {
	due, err := c.Store.DueTasks(now.Add(c.warmLead()))
	if err != nil {
		return
	}
	for _, task := range due {
		moment := ""
		if task.NotBefore != nil {
			moment = *task.NotBefore
		}
		if err := c.Store.Tx(func(tx *store.Store) error {
			if err := tx.SetTaskStatus(task.ID, store.TaskOpen); err != nil {
				return err
			}
			return tx.Append(EventTaskStarted, c.idsOf(task), map[string]any{
				"notBefore": moment, "lead": c.warmLead().String(),
			})
		}); err != nil {
			continue
		}
		c.Start(task.ID)
	}
}

func (c *Core) startDueSteps(ctx context.Context, now time.Time) {
	due, err := c.Store.DueSteps(now, c.warmLead())
	if err != nil {
		return
	}
	for _, step := range due {
		task, err := c.Store.GetTask(step.TaskID)
		if err != nil {
			continue
		}

		if task.Status == store.TaskScheduled {
			continue
		}

		if status, err := c.openness(task); err != nil || status != store.TaskOpen {
			continue
		}
		siblings, err := c.Store.ListSteps(task.ID)
		if err != nil || !isRunnable(siblings, step.ID, now, c.warmLead()) {
			continue
		}
		moment := ""
		if step.Moment != nil {
			moment = *step.Moment
		}
		eventIDs := store.EventIDs{TaskID: task.ID, StepID: step.ID}
		if err := c.Store.Tx(func(tx *store.Store) error {
			claimed, err := tx.ClaimStep(step.ID)
			if err != nil {
				return err
			}
			if !claimed {
				return errNotLanded
			}
			if err := tx.Append(EventStepDue, eventIDs, map[string]any{
				"moment": moment, "title": step.Title, "kind": string(step.Kind),
			}); err != nil {
				return err
			}
			return tx.Append(runner.EventStepClaimed, eventIDs, map[string]any{
				"kind": string(step.Kind), "title": step.Title,
			})
		}); err != nil {
			continue
		}
		claimedStep, err := c.Store.GetStep(step.ID)
		if err != nil {
			continue
		}

		_ = c.Store.FinishStep(claimedStep.ID, store.StepDone,
			"the moment came round and the conversation read it", "")
		c.appendItem(c.loopChannel(),
			prompts.LoopMoment(moment, claimedStep.Title, claimedStep.Brief), task.Goal)

		c.wait.Add(1)
		go func(task store.Task) {
			defer c.wait.Done()
			_ = c.Run(context.Background(), task.ID)
		}(task)
	}
}

func isRunnable(steps []store.Step, stepID string, now time.Time, lead time.Duration) bool {
	for _, step := range runnableSteps(steps, now, lead) {
		if step.ID == stepID {
			return true
		}
	}
	return false
}

func (c *Core) startAfter(awaitedID string) {
	waiting, err := c.Store.TasksAfter(awaitedID)
	if err != nil {
		return
	}
	awaited, err := c.Store.GetTask(awaitedID)
	if err != nil {
		return
	}

	status, err := c.openness(awaited)
	if err != nil {
		return
	}
	awaited.Status = status
	for _, task := range waiting {
		c.startWaiter(task, awaited)
	}
}

func (c *Core) sweepAfter() {
	waiting, err := c.Store.TasksWaitingAfter()
	if err != nil {
		return
	}
	for _, task := range waiting {
		awaited, err := c.Store.GetTask(*task.AfterTaskID)
		if err != nil {
			continue
		}
		status, err := c.openness(awaited)
		if err != nil || !finished(status) {
			continue
		}
		awaited.Status = status
		c.startWaiter(task, awaited)
	}
}

func (c *Core) startWaiter(task store.Task, awaited store.Task) {
	if err := c.Store.Tx(func(tx *store.Store) error {
		started, err := tx.StartScheduled(task.ID)
		if err != nil {
			return err
		}
		if !started {
			return errNotLanded
		}
		return tx.Append(EventTaskStarted, c.idsOf(task), map[string]any{
			"after": awaited.ID, "awaitedStatus": string(awaited.Status),
		})
	}); err != nil {
		return
	}
	c.Start(task.ID)
}

func finished(status store.TaskStatus) bool {
	return status == store.TaskClosed || status == store.TaskCancelled
}

func (c *Core) idsOf(task store.Task) store.EventIDs {
	return store.EventIDs{TaskID: task.ID}
}
