package core

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	// EnvTaskTokens and EnvTaskModelCalls are the most input and output
	// tokens, and the most model calls, one task may use across the main
	// agent and its workers. Unset or 0 sets no limit.
	EnvTaskTokens     = "ERRATA_AGENT_TASK_TOKENS"
	EnvTaskModelCalls = "ERRATA_AGENT_TASK_MODEL_CALLS"

	ViaLimit = "limit"
)

func limitFrom(name string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// overLimit reports whether the task has reached a spending limit, and stops
// the task the first time it has.
func (c *Core) overLimit(taskID string) bool {
	maxTokens, maxCalls := limitFrom(EnvTaskTokens), limitFrom(EnvTaskModelCalls)
	if taskID == "" || (maxTokens == 0 && maxCalls == 0) {
		return false
	}
	tokens, calls, err := c.Store.TaskSpend(taskID)
	if err != nil {
		return false
	}
	var name string
	var limit, spent int64
	switch {
	case maxTokens > 0 && tokens >= maxTokens:
		name, limit, spent = EnvTaskTokens, maxTokens, tokens
	case maxCalls > 0 && calls >= maxCalls:
		name, limit, spent = EnvTaskModelCalls, maxCalls, calls
	default:
		return false
	}
	if _, stopped := c.limited.LoadOrStore(taskID, true); stopped {
		return true
	}
	_ = c.Store.Append(EventTaskOverLimit, store.EventIDs{TaskID: taskID}, map[string]any{
		"setting": name, "limit": limit, "spent": spent,
	})
	// The run that asked holds the task's lock, which cancelling takes.
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		c.stopOverLimit(taskID, name, limit, spent)
	}()
	return true
}

// stopOverLimit cancels what the task still has running and tells the owner.
func (c *Core) stopOverLimit(taskID, name string, limit, spent int64) {
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return
	}
	unit := "tokens"
	if name == EnvTaskModelCalls {
		unit = "model calls"
	}
	cause := fmt.Sprintf("The server stopped this task: it used %d %s and %s allows %d.",
		spent, unit, name, limit)
	_, _ = c.cancelBecause(taskID, false, ViaLimit, cause)
	goal := clip(oneLine(c.goalAsCreated(task)), notify.CancelledGoal)
	c.Push.Say(notify.Message(taskID, fmt.Sprintf(
		"I stopped work on %q. It used %d %s, and the limit set in %s is %d.",
		goal, spent, unit, name, limit)))
}
