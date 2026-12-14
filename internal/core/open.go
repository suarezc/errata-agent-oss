package core

import (
	"time"

	"errata-agent/internal/store"
)

type Moving struct {
	Steps []string

	Parks []string

	Owed bool

	At string

	Begun bool
}

func (m Moving) Any() bool {
	return len(m.Steps) > 0 || len(m.Parks) > 0 || m.Owed
}

func Openness(db *store.Store, task store.Task, now time.Time) (store.TaskStatus, Moving, error) {
	switch task.Status {
	case store.TaskCancelling, store.TaskCancelled:

		return task.Status, Moving{}, nil
	}
	moving, err := movingUnder(db, task, now)
	if err != nil {
		return "", Moving{}, err
	}
	switch {
	case moving.Any():
		return store.TaskOpen, moving, nil
	case task.Status == store.TaskClosed:

		return store.TaskClosed, moving, nil
	case !moving.Begun:
		return store.TaskOpen, moving, nil
	}
	return store.TaskClosed, moving, nil
}

func movingUnder(db *store.Store, task store.Task, now time.Time) (Moving, error) {
	var m Moving
	steps, err := db.ListSteps(task.ID)
	if err != nil {
		return Moving{}, err
	}
	window := parkExpiry()
	for _, step := range steps {
		switch step.Status {
		case store.StepPending, store.StepClaimed, store.StepWaiting:
			m.Steps = append(m.Steps, step.ID)
		case store.StepParked:

			if at, ok := store.ParkedAt(step); !ok || now.Sub(at) < window {
				m.Parks = append(m.Parks, step.ID)
			}
		}
	}
	said, err := db.ListSaid(task.ID)
	if err != nil {
		return Moving{}, err
	}
	for _, artifact := range said {
		m.Begun, m.At = true, artifact.CreatedAt
		m.Owed, _ = artifact.Meta[store.MetaUndelivered].(bool)
	}
	m.Begun = m.Begun || len(steps) > 0
	return m, nil
}

func (c *Core) openness(task store.Task) (store.TaskStatus, error) {
	status, _, err := Openness(c.Store, task, c.now())
	return status, err
}

func (c *Core) statusOf(taskID string) (store.TaskStatus, error) {
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return "", err
	}
	return c.openness(task)
}

func (c *Core) taskStillOpen(taskID string) (bool, error) {
	status, err := c.statusOf(taskID)
	if err != nil {
		return false, err
	}
	return status == store.TaskOpen, nil
}

func (c *Core) seen(task store.Task) (store.Task, error) {
	status, moving, err := Openness(c.Store, task, c.now())
	if err != nil {
		return store.Task{}, err
	}
	task.Status = status
	if task.ClosedAt == nil && status == store.TaskClosed && moving.At != "" {
		at := moving.At
		task.ClosedAt = &at
	}
	return task, nil
}
