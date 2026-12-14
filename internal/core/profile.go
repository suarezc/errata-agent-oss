package core

import (
	"context"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
)

// Profile makes Core one kind of agent: the system text its conversation runs
// on, the tools it offers, whether its writer seat writes up each day and
// week, and whether a model or tool failure is sent to the person it texts. A
// worker keeps the shared worker text whatever the profile.
type Profile struct {
	System func() string
	// SearchSystem, when set, replaces System and is told whether the agent
	// seat's hosted web search is on for the turn.
	SearchSystem func(searches bool) string
	// Toolset nil offers the whole shared table.
	Toolset       runner.Toolset
	Consolidates  bool
	TellsFailures bool
	// WebDomains, when set, is read as each conversation, worker and verdict
	// starts, and limits every seat's hosted web search to the domains it
	// returns. No domains, or a provider that takes no list, turns it off.
	WebDomains func() []string
}

// Owner is the profile of the owner's own agent. Core starts with it.
var Owner = Profile{System: prompts.AgentSystem, Consolidates: true, TellsFailures: true}

// Use sets the profile. Call it before the first message.
func (c *Core) Use(p Profile) {
	if p.System == nil && p.SearchSystem != nil {
		search := p.SearchSystem
		p.System = func() string { return search(false) }
	}
	if p.System == nil {
		p.System = prompts.AgentSystem
	}
	c.profile = p
	c.Runner.Toolset = p.Toolset
}

// Queue records a message and puts it in front of the conversation without
// taking a turn. Turn takes it.
func (c *Core) Queue(door, text string, under Under) {
	w := c.win(c.loopChannel())
	c.enqueue(door, text, under, w)
}

// Notice puts text that no one sent as a message, such as a record another
// party wrote, in front of the conversation without taking a turn.
func (c *Core) Notice(text string) {
	c.appendItem(c.loopChannel(), text, text)
}

// Turn takes a turn on what is queued, unless one is running; a running turn
// reads what arrives before its next call.
func (c *Core) Turn(ctx context.Context) { c.nudge(ctx) }

// Busy reports whether the conversation is taking a turn or a worker runs.
func (c *Core) Busy() bool {
	w := c.win(c.loopChannel())
	if !w.running.TryLock() {
		return true
	}
	w.running.Unlock()
	return c.liveWorkers() > 0
}
