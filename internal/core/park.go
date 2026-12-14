package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

type parkedRun struct {
	span  store.Task
	step  store.Step
	win   *window
	items []model.Item
}

const (
	EventWorkerParked = "worker.parked"

	EventWorkerResumed = "worker.resumed"

	EventStepRetired = "step.retired"
)

const (
	RetiredExpiry = "expiry"

	RetiredTaskClosed = "task closed"

	RetiredRestart = "the server restarted"
)

const EnvParkExpiry = store.EnvParkExpiry

const DefaultParkExpiry = store.DefaultParkExpiry

func parkExpiry() time.Duration { return store.ParkExpiry() }

func (c *Core) parkRun(r *oneRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live[r.step.ID] == r.win {
		delete(c.live, r.step.ID)
	}
	if c.parked == nil {
		c.parked = map[string]*parkedRun{}
	}
	var items []model.Item
	if r.conv != nil {
		items = r.conv.Items
	}
	c.parked[r.step.ID] = &parkedRun{span: r.span, step: r.step, win: r.win, items: items}
}

var (
	errNotResumed = errors.New("the parked worker was not resumed")
	errNotLanded  = errors.New("the step had already moved on")
)

func (c *Core) takePark(stepID string) (*parkedRun, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	one, found := c.parked[stepID]
	if found {
		delete(c.parked, stepID)
	}
	return one, found
}

func (c *Core) resumeParked(one *parkedRun, text string) bool {
	var step store.Step
	span := one.span
	if err := c.Store.Tx(func(tx *store.Store) error {
		reopened, err := tx.ReopenStep(one.step.ID, store.StepParked)
		if err != nil {
			return err
		}
		if !reopened {
			return errNotResumed
		}
		claimed, err := tx.ClaimStep(one.step.ID)
		if err != nil {
			return err
		}
		if !claimed {
			return errNotResumed
		}
		if step, err = tx.GetStep(one.step.ID); err != nil {
			return err
		}
		if fresh, err := tx.GetTask(one.span.ID); err == nil {
			span = fresh
		}
		if err := tx.Append(runner.EventStepClaimed,
			store.EventIDs{TaskID: span.ID, StepID: step.ID},
			map[string]any{"kind": string(step.Kind), "title": step.Title}); err != nil {
			return err
		}
		return tx.Append(EventWorkerResumed,
			store.EventIDs{TaskID: span.ID, StepID: step.ID},
			map[string]any{"chars": len([]rune(text))})
	}); err != nil {
		return false
	}

	one.win.push(model.UserItem(prompts.LoopSteered(text)), "")
	one.step = step
	one.span = span
	c.runWorker(span, step, one)
	return true
}

func (c *Core) retireParkedFor(ctx context.Context, taskID, why string) int {
	steps, err := c.Store.ListSteps(taskID)
	if err != nil {
		return 0
	}
	retired := 0
	for _, step := range steps {
		if step.Status != store.StepParked {
			continue
		}

		if c.retire(ctx, step, why, false) {
			retired++
		}
	}
	return retired
}

func (c *Core) expireParks(ctx context.Context, now time.Time) int {
	parked, err := c.Store.ParkedSteps()
	if err != nil {
		return 0
	}
	window := parkExpiry()
	retired := 0
	for _, step := range parked {
		if at, ok := store.ParkedAt(step); ok && now.Sub(at) < window {
			continue
		}
		if c.retire(ctx, step, RetiredExpiry, true) {
			retired++
		}
	}
	return retired
}

func (c *Core) retire(ctx context.Context, step store.Step, why string, wake bool) bool {
	age := time.Duration(0)
	if at, ok := store.ParkedAt(step); ok {
		age = c.now().Sub(at)
	}
	if err := c.Store.Tx(func(tx *store.Store) error {
		landed, err := tx.RetireStep(step.ID, "the park was retired: "+why)
		if err != nil {
			return err
		}
		if !landed {
			return errNotLanded
		}
		return tx.Append(EventStepRetired,
			store.EventIDs{TaskID: step.TaskID, StepID: step.ID},
			map[string]any{"why": why, "age": age.Round(time.Second).String(),
				"title": step.Title})
	}); err != nil {
		return false
	}

	c.takePark(step.ID)

	c.Runner.YieldKept(ctx, step, runner.ReasonRetired, "")
	c.Runner.FreeWorkerBox(ctx, step, "the parked worker was retired")
	if wake {
		c.appendItem(c.loopChannel(), prompts.LoopHappened(fmt.Sprintf(
			"Worker %s was retired after standing parked for %s (%s). "+
				"It is not coming back and the page it held is gone.",
			step.ID, age.Round(time.Second), why)), c.goalOf(step.TaskID))
		c.Start(step.TaskID)
	}
	return true
}
