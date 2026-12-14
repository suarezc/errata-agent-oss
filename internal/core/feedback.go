package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"errata-agent/internal/store"
)

const (
	EventTaskFeedback = store.EventTaskFeedback
	EventTaskReopened = "task.reopened"
)

const ReopenedByFeedback = "feedback"

func (c *Core) Feedback(ctx context.Context, taskID, text, via string) (store.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return store.Task{}, errors.New("feedback on a task is what the owner said about it")
	}
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return store.Task{}, err
	}
	if strings.TrimSpace(via) == "" {
		via = ViaChannel
	}
	task, err = c.Store.FeedbackOnTask(task.ID, text, c.ownerTime(), via)
	if err != nil {
		return store.Task{}, err
	}

	if task.Status == store.TaskCancelling || task.Status == store.TaskCancelled {
		return task, nil
	}
	status, err := c.openness(task)
	if err != nil {
		return store.Task{}, err
	}
	if status == store.TaskOpen {

		c.Start(task.ID)
		return task, nil
	}

	_ = c.Store.Append(EventTaskReopened, store.EventIDs{TaskID: task.ID}, map[string]any{
		"reason": ReopenedByFeedback, "was": string(status), "text": text,
	})

	if err := c.reopenWork(task, text); err != nil {
		return store.Task{}, err
	}
	c.Start(task.ID)
	return task, nil
}

func (c *Core) reopenWork(task store.Task, said string) error {
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		return err
	}
	c.appendItem(c.loopChannel(), reopenBrief(said, steps), task.Goal)
	return nil
}

func reopenBrief(said string, steps []store.Step) string {
	var b strings.Builder
	b.WriteString("The owner says this task got it wrong, in their own words:\n\n")
	b.WriteString(strings.TrimSpace(said))
	b.WriteString("\n\nWhat this task did before they said so:\n")
	for _, step := range steps {
		fmt.Fprintf(&b, "\n- %s (%s)", strings.TrimSpace(step.Title), step.Status)
		if summary := oneLine(strings.TrimSpace(step.Summary)); summary != "" {
			b.WriteString(": " + summary)
		}
	}
	return b.String()
}
