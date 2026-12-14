package core

import (
	"errata-agent/internal/store"
)

func (c *Core) ListTasks() ([]store.Task, error) {
	tasks, err := c.Store.ListTasks()
	if err != nil {
		return nil, err
	}
	out := make([]store.Task, 0, len(tasks))
	for _, row := range tasks {

		task, err := c.seen(row)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}
