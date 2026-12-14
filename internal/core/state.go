package core

import (
	"sort"
	"strings"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const ClosedTasks = 10

const AnswerChars = 400

func (c *Core) State() (State, error) {
	tasks, err := c.Store.ListTasks()
	if err != nil {
		return State{}, err
	}
	state := State{Messages: c.channelMessages(ChannelMessages)}
	if owner, err := c.Store.GetOwner(); err == nil {
		state.Owner = owner
	}

	if standing, err := c.Store.StandingWindow(store.StandingWindowSize); err == nil {
		state.Standing = standing
	}

	state.Preferences = runner.Preferences(c.Store)

	state.OnePager = runner.OnePager(c.Store)

	if owed, err := c.Store.OpenEntries(); err == nil {
		state.Ledger = owed
	}

	if wakes, err := c.Store.StandingWakes(); err == nil {
		state.Wakes = wakes
	}

	closed := []store.Task{}
	for i := len(tasks) - 1; i >= 0; i-- {
		task, err := c.seen(tasks[i])
		if err != nil {
			return State{}, err
		}
		switch task.Status {
		case store.TaskOpen:
			live, err := c.taskState(task)
			if err != nil {
				return State{}, err
			}
			state.Tasks = append(state.Tasks, live)
		default:
			closed = append(closed, task)
		}
	}

	// Answers are read only for the kept tasks, because State runs before every reply and closed tasks only grow.
	sort.SliceStable(closed, func(i, j int) bool { return closedAt(closed[i]) < closedAt(closed[j]) })
	if len(closed) > ClosedTasks {
		closed = closed[len(closed)-ClosedTasks:]
	}
	for _, task := range closed {
		state.Recent = append(state.Recent, c.closedTask(task))
	}
	return state, nil
}

func closedAt(task store.Task) string {
	if task.ClosedAt == nil {
		return ""
	}
	return *task.ClosedAt
}

func (c *Core) taskState(task store.Task) (TaskState, error) {
	out := TaskState{
		ID: task.ID, Goal: task.Goal, Status: string(task.Status),
		CreatedAt: task.CreatedAt,
	}
	if task.AfterTaskID != nil {
		out.After = *task.AfterTaskID
	}
	steps, err := c.Store.ListSteps(task.ID)
	if err != nil {
		return TaskState{}, err
	}
	for _, step := range steps {
		live := StepState{
			ID: step.ID, Kind: string(step.Kind), Title: step.Title,
			Status: string(step.Status), Summary: prompts.StepNote(step),
		}
		if step.Moment != nil {
			live.Moment = *step.Moment
		}

		if step.Status == store.StepClaimed {
			live.Progress = c.stepProgress(step.ID)
		}
		out.Steps = append(out.Steps, live)
	}
	return out, nil
}

func (c *Core) closedTask(task store.Task) ClosedTask {
	out := ClosedTask{ID: task.ID, Goal: task.Goal, ClosedAt: closedAt(task)}
	if answer, err := Answer(c.Store, task.ID); err == nil {
		out.Answer = clip(strings.TrimSpace(answer), AnswerChars)
	}

	if steps, err := c.Store.ListSteps(task.ID); err == nil {
		for _, step := range steps {
			out.Acts += step.Usage.Acts()
		}
	}
	return out
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n || n <= 1 {
		return text
	}
	return string(runes[:n-1]) + "…"
}
