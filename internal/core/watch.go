package core

import (
	"encoding/json"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

const EventWatchJudged = "watch.judged"

func (c *Core) startJudging(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.judging == nil {
		c.judging = map[string]bool{}
	}
	if c.judging[id] {
		return false
	}
	c.judging[id] = true
	return true
}

func (c *Core) doneJudging(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.judging, id)
}

func (c *Core) isJudging(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.judging[id]
}

// watchBusy is the id of a watcher still running on the watch, or "held" where
// a true verdict waits for a worker slot, or "". A fire on a busy watch is
// claimed and not judged, so one trip starts one watcher.
func (c *Core) watchBusy(wake store.Wake) string {
	if wake.Held != "" {
		return "held"
	}
	c.mu.Lock()
	running := make([]string, 0, len(c.live))
	for id := range c.live {
		running = append(running, id)
	}
	c.mu.Unlock()
	for _, id := range running {
		step, err := c.Store.GetStep(id)
		if err == nil && step.Meta[store.StepMetaWatch] == wake.ID {
			return id
		}
	}
	return ""
}

// fireWatch runs the verdict step for a watch's fire at, off the tick. A
// false verdict adds nothing to the loop's window and starts no turn.
func (c *Core) fireWatch(wake store.Wake, at time.Time) {
	if !c.startJudging(wake.ID) {
		return
	}
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		defer c.doneJudging(wake.ID)
		ctx, cancel := c.background()
		defer cancel()
		c.verdictReached(wake, at, c.judge(ctx, wake, at))
	}()
}

func (c *Core) verdictReached(wake store.Wake, at time.Time, verdict Verdict) {
	judged, err := c.Store.JudgeWake(wake.ID, verdict.Trigger, c.now())
	if err != nil {
		judged = wake
	}
	_ = c.Store.Append(EventWatchJudged, store.EventIDs{TaskID: wake.TaskID},
		map[string]any{"wake": wake.ID, "at": store.Stamp(at), "trigger": verdict.Trigger,
			"stop": verdict.Stop, "why": verdict.Why, "read": verdict.Read,
			"calls": verdict.Calls, "tools": verdict.Tools, "falses": judged.Falses})

	fire := prompts.WatchFire{ID: wake.ID, Kind: string(wake.Kind),
		At:    prompts.InZone(at, c.ownerZone()).Format(prompts.MomentFormat),
		Every: wake.Every, Prompt: wake.Prompt}
	woke := false
	if verdict.Stop {
		c.stopWatch(judged, fire, verdict)
		woke = true
	}
	switch verdict.Trigger {
	case store.VerdictTrue:
		c.deliver(judged, watchDelivery{At: store.Stamp(at), Why: verdict.Why,
			Read: verdict.Read})
	case store.VerdictUnreadable:
		next := ""
		if fresh, err := c.Store.GetWake(wake.ID); err == nil && fresh.Standing() {
			next = c.wakeTime(fresh.At)
		}
		c.appendItem(c.loopChannel(),
			prompts.LoopWatchUnreadable(fire, wake.Trigger, verdict.Why, next),
			c.wakeGoal(judged))
		woke = true
	}
	if woke {
		c.Start(wake.TaskID)
	}
}

const (
	EventWatchDelivered = "watch.delivered"

	// EventWatchHeld is a true verdict that found every worker slot taken. It
	// is delivered on a later tick.
	EventWatchHeld = "watch.held"
)

// WatcherBaseline caps the earlier artifacts listed in a watcher's brief.
const WatcherBaseline = 10

type watchDelivery struct {
	At   string   `json:"at"`
	Why  string   `json:"why"`
	Read []string `json:"read"`
}

func (c *Core) deliver(wake store.Wake, delivery watchDelivery) {
	if live := c.liveWorkers(); live >= LiveWorkers {
		held, _ := json.Marshal(delivery)
		if err := c.Store.HoldWake(wake.ID, string(held)); err != nil {
			return
		}
		_ = c.Store.Append(EventWatchHeld, store.EventIDs{TaskID: wake.TaskID},
			map[string]any{"wake": wake.ID, "at": delivery.At, "live": live})
		return
	}
	c.spawnWatcher(wake, delivery)
}

// deliverHeld starts the watchers that waited for a worker slot, oldest first.
func (c *Core) deliverHeld() {
	held, err := c.Store.HeldWakes()
	if err != nil {
		return
	}
	for _, wake := range held {
		if c.liveWorkers() >= LiveWorkers {
			return
		}
		var delivery watchDelivery
		if err := json.Unmarshal([]byte(wake.Held), &delivery); err != nil {
			continue
		}
		if took, err := c.Store.TakeHeld(wake.ID, wake.Held); err != nil || !took {
			continue
		}
		c.spawnWatcher(wake, delivery)
	}
}

const WatchSpanBy = "watch"

// spawnWatcher starts a worker on the watch's brief, under the span the watch
// was set in where that span is open, and under a span of its own otherwise.
func (c *Core) spawnWatcher(wake store.Wake, delivery watchDelivery) {
	span, open := c.joins(wake.TaskID)
	if !open {
		var err error
		span, err = c.createTaskWith("Watch: "+oneLine(wake.Watch), store.Constraints{},
			nil, "", "", map[string]any{"by": WatchSpanBy, "wake": wake.ID})
		if err != nil {
			return
		}
		if err := c.beginWork(span); err != nil {
			return
		}
	}
	earlier := []prompts.Earlier{}
	written, _ := c.Store.WatchArtifacts(wake.ID, WatcherBaseline)
	ids := make([]string, 0, len(written))
	for _, artifact := range written {
		earlier = append(earlier, prompts.Earlier{ID: artifact.ID, Title: artifact.Title,
			At: c.wakeTime(artifact.CreatedAt)})
		ids = append(ids, artifact.ID)
	}
	fired := delivery.At
	if at, err := time.Parse(time.RFC3339, delivery.At); err == nil {
		fired = prompts.InZone(at, c.ownerZone()).Format(prompts.MomentFormat)
	}
	brief := prompts.WatcherBrief(wake.ID, fired, wake.Watch, wake.Trigger, delivery.Why,
		wake.Deliverable, wake.Stop, earlier)
	step, err := c.spawnWorkerWith(span, wake.EntryID, clip(oneLine("Watch: "+wake.Watch), WorkTitle),
		brief, map[string]any{store.StepMetaWatch: wake.ID})
	if err != nil {
		return
	}
	_ = c.Store.Append(EventWatchDelivered, store.EventIDs{TaskID: span.ID, StepID: step.ID},
		map[string]any{"wake": wake.ID, "at": delivery.At, "why": delivery.Why,
			"earlier": ids})
}

const EventWatchStopped = "watch.stopped"

// stopWatch ends a watch whose stop condition held, as unwake would, and puts
// one item on the loop's window saying so.
func (c *Core) stopWatch(wake store.Wake, fire prompts.WatchFire, verdict Verdict) {
	ended := !wake.Standing()
	if !ended {
		_, err := c.endOneWake(wake.ID)
		ended = err == nil
	}
	_ = c.Store.Append(EventWatchStopped, store.EventIDs{TaskID: wake.TaskID},
		map[string]any{"wake": wake.ID, "why": verdict.Why, "ended": ended})
	c.appendItem(c.loopChannel(), prompts.LoopWatchStopped(fire, wake.Stop, verdict.Why),
		c.wakeGoal(wake))
}
