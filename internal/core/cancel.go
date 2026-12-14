package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const (
	ViaChannel   = "channel"
	ViaOwnerPage = "owner-page"
)

func (c *Core) Cancel(taskID string) (store.Task, error) { return c.cancel(taskID, true, "") }

func (c *Core) CancelVia(taskID, via string) (store.Task, error) {
	return c.cancel(taskID, true, via)
}

func (c *Core) CancelSaid(taskID, via string) (store.Task, error) {
	return c.cancel(taskID, false, via)
}

func (c *Core) cancel(taskID string, tell bool, via string) (store.Task, error) {
	return c.cancelBecause(taskID, tell, via, "The owner cancelled this task.")
}

// cancelBecause cancels a task; cause is the first sentence of its report.
func (c *Core) cancelBecause(taskID string, tell bool, via, cause string) (store.Task, error) {
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return store.Task{}, err
	}

	status, err := c.openness(task)
	if err != nil {
		return store.Task{}, err
	}
	if status != store.TaskOpen {
		return task, nil
	}

	if err := c.Store.SetTaskStatus(taskID, store.TaskCancelled); err != nil {
		return store.Task{}, err
	}

	c.Runner.StopTask(taskID)
	c.Runner.CloseKeptForTask(context.Background(), taskID, runner.ReasonCancelled)
	c.endWakesFor(taskID)

	lock := c.lockFor(taskID)
	lock.Lock()
	defer lock.Unlock()

	if _, already := c.Store.FirstEventOfType(taskID, EventTaskCancelled); already == nil {
		return c.Store.GetTask(taskID)
	}

	if task, err = c.Store.GetTask(taskID); err != nil {
		return store.Task{}, err
	}
	c.retireParkedFor(context.Background(), taskID, RetiredTaskClosed)

	goal := clip(oneLine(c.goalAsCreated(task)), notify.CancelledGoal)
	if err := c.Store.Tx(func(tx *store.Store) error {
		skipped, err := tx.SkipPendingSteps(taskID)
		if err != nil {
			return err
		}
		body, err := report(tx, task, fmt.Sprintf(
			"%s %d step(s) that had not started were skipped; "+
				"anything already running was stopped where it stood.", cause, skipped))
		if err != nil {
			return err
		}
		artifact, err := tx.AddArtifact(store.ArtifactInput{
			TaskID: taskID, EntryID: tx.EntryUnder(taskID),
			Kind: store.KindReport, Title: "Report — cancelled", Body: body,
		})
		if err != nil {
			return err
		}
		payload := map[string]any{"skipped": skipped}
		return tx.Append(EventTaskCancelled, store.EventIDs{
			TaskID: taskID, ArtifactID: artifact.ID,
		}, withVia(payload, via))
	}); err != nil {
		return store.Task{}, err
	}

	c.startAfter(taskID)

	if tell {

		c.Push.Say(notify.Cancelled(task.ID, goal))
	}

	return c.Store.GetTask(taskID)
}

func (c *Core) goalAsCreated(task store.Task) string {
	if event, err := c.Store.FirstEventOfType(task.ID, EventTaskCreated); err == nil {
		var payload struct {
			Goal string `json:"goal"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil &&
			strings.TrimSpace(payload.Goal) != "" {
			return strings.TrimSpace(payload.Goal)
		}
	}
	goal := task.Goal
	if cut := strings.Index(goal, "\n\nAmended "); cut >= 0 {
		goal = goal[:cut]
	}
	return strings.TrimSpace(goal)
}

func withVia(payload map[string]any, via string) map[string]any {
	if strings.TrimSpace(via) != "" {
		payload["via"] = via
	}
	return payload
}

func stepOf(artifact store.Artifact) string {
	if artifact.StepID == nil {
		return ""
	}
	return *artifact.StepID
}

func (c *Core) Flag(kind, id, reason string) (store.Event, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return store.Event{}, errors.New("a flag needs a reason — what was wrong about it")
	}
	ids := store.EventIDs{}
	switch kind {
	case "step":
		step, err := c.Store.GetStep(id)
		if err != nil {
			return store.Event{}, err
		}
		ids.TaskID, ids.StepID = step.TaskID, step.ID
	case "artifact":
		artifact, err := c.Store.GetArtifact(id)
		if err != nil {
			return store.Event{}, err
		}
		ids.ArtifactID = artifact.ID
		if artifact.TaskID != nil {
			ids.TaskID = *artifact.TaskID
		}
		if artifact.StepID != nil {
			ids.StepID = *artifact.StepID
		}
	default:
		return store.Event{}, fmt.Errorf("nothing of kind %q can be flagged", kind)
	}
	if err := c.Store.Append(EventOwnerFlagged, ids, map[string]any{
		"kind": kind, "id": id, "reason": reason,
	}); err != nil {
		return store.Event{}, err
	}
	events, err := c.Store.EventsForTask(ids.TaskID)
	if err != nil || len(events) == 0 {
		return store.Event{}, err
	}
	return events[len(events)-1], nil
}
