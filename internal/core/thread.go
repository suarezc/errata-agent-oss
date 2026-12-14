package core

import (
	"errata-agent/internal/store"
)

type Thread struct {
	Task store.Task `json:"task"`

	Standing  []store.StandingDocument `json:"standing"`
	Steps     []store.Step             `json:"steps"`
	Artifacts []store.Artifact         `json:"artifacts"`
	Events    []store.Event            `json:"events"`

	Usage Usage `json:"usage"`

	Wakes []store.Wake `json:"wakes,omitempty"`
}

func (c *Core) Thread(taskID string) (Thread, error) {
	row, err := c.Store.GetTask(taskID)
	if err != nil {
		return Thread{}, err
	}

	task, err := c.seen(row)
	if err != nil {
		return Thread{}, err
	}
	steps, err := c.Store.ListSteps(taskID)
	if err != nil {
		return Thread{}, err
	}
	artifacts, err := c.Store.ListArtifacts(taskID)
	if err != nil {
		return Thread{}, err
	}
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		return Thread{}, err
	}
	usage, err := c.Usage(taskID)
	if err != nil {
		return Thread{}, err
	}
	thread := Thread{
		Task: task, Steps: steps, Artifacts: artifacts,
		Events: events, Usage: usage,
	}
	if wakes, err := c.Store.StandingWakes(); err == nil {
		thread.Wakes = wakes
	}
	if standing, err := c.Store.StandingReadByTask(taskID); err == nil {
		thread.Standing = standing
	}
	return thread, nil
}
