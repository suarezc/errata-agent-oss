package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	EventWakeSet   = "wake.set"
	EventWakeEnded = "wake.ended"
	EventWakeFired = "wake.fired"
)

const (
	WakeSet   = "set"
	WakeEnded = "ended"
)

const WakeGrace = time.Minute

func (c *Core) setWake(in schema.WakeArgs) schema.WakeResult {
	if in.Prompt == "" {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven,
			Detail: "a wake carries a prompt: what the woken turn is for"}
	}
	kind, err := wakeKind(in.Kind)
	if err != nil {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments, Detail: err.Error()}
	}
	at, err := time.Parse(time.RFC3339, in.At)
	if err != nil {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments,
			Detail: fmt.Sprintf("wake is for %q, which is not a moment this reads; it "+
				"reads RFC3339 with an offset, like 2026-11-03T07:00:00-05:00", in.At)}
	}
	now := c.now()
	if !at.After(now) {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments,
			Detail: fmt.Sprintf("wake is for %s, which has already gone by: a wake is "+
				"set for a moment ahead of now, which is %s",
				at.Format(time.RFC3339), now.Format(time.RFC3339))}
	}
	if _, err := everyDuration(in.Every); err != nil {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments, Detail: err.Error()}
	}
	if refused, ok := watchShape(in); !ok {
		return refused
	}
	if in.Entry != "" {
		entry, open := c.Store.OpenEntryNamed(in.Entry)
		if !open {
			return schema.WakeResult{Status: schema.StatusRefused,
				Reason: schema.ReasonEntryNotOpen,
				Detail: fmt.Sprintf("%s is not an open entry", in.Entry)}
		}
		in.Entry = entry.ID
	}
	threshold := 0
	if in.Threshold != nil && *in.Threshold > 0 {
		threshold = *in.Threshold
	}
	var wake store.Wake
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		wake, err = tx.AddWake(store.WakeInput{
			Kind: kind, At: at, Every: in.Every, ThresholdMin: threshold,
			Prompt: in.Prompt, Trigger: in.Trigger, EntryID: in.Entry,
			Watch: in.Watch, Deliverable: in.Deliverable, Stop: in.Stop,
		})
		if err != nil {
			return err
		}
		return tx.Append(EventWakeSet, store.EventIDs{TaskID: wake.TaskID},
			map[string]any{"wake": wake.ID, "image": wake})
	}); err != nil {
		return schema.WakeResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()}
	}
	return schema.WakeResult{Status: WakeSet, Wake: wake.ID, Kind: string(wake.Kind),
		At: c.wakeTime(wake.At), Every: wake.Every}
}

func watchShape(in schema.WakeArgs) (schema.WakeResult, bool) {
	refuse := func(detail string) (schema.WakeResult, bool) {
		return schema.WakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments, Detail: detail}, false
	}
	switch {
	case in.Watch == "" && (in.Deliverable != "" || in.Stop != ""):
		return refuse("deliverable and stop belong to a watch, and this wake gives no " +
			"watch: give watch as well, or leave them null")
	case in.Watch != "" && in.Trigger == "":
		return refuse("a watch carries a trigger: the condition each fire is checked against")
	}
	return schema.WakeResult{}, true
}

func (c *Core) endWake(id string) schema.UnwakeResult {
	if id == "" {
		return schema.UnwakeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven}
	}
	wake, err := c.Store.GetWake(id)
	if err != nil {
		return schema.UnwakeResult{Status: schema.StatusNotFound, Wake: id}
	}
	if !wake.Standing() {
		return schema.UnwakeResult{Status: schema.StatusRefused, Wake: wake.ID,
			Reason: WakeAlreadyEnded,
			Detail: fmt.Sprintf("%s ended %s", wake.ID, c.wakeTime(wake.Ended))}
	}
	ended, err := c.endOneWake(wake.ID)
	if err != nil {
		return schema.UnwakeResult{Status: schema.StatusError, Wake: wake.ID,
			Reason: schema.ReasonStoreError, Detail: err.Error()}
	}
	return schema.UnwakeResult{Status: WakeEnded, Wake: ended.ID}
}

const WakeAlreadyEnded = "already_ended"

func (c *Core) endOneWake(id string) (store.Wake, error) {
	var ended store.Wake
	err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		ended, err = tx.EndWake(id)
		if err != nil {
			return err
		}
		return tx.Append(EventWakeEnded, store.EventIDs{TaskID: ended.TaskID},
			map[string]any{"wake": ended.ID, "image": ended})
	})
	return ended, err
}

func (c *Core) endWakesFor(taskID string) int {
	if strings.TrimSpace(taskID) == "" {
		return 0
	}
	wakes, err := c.Store.StandingWakes()
	if err != nil {
		return 0
	}
	ended := 0
	for _, wake := range wakes {
		if wake.TaskID != taskID {
			continue
		}
		if _, err := c.endOneWake(wake.ID); err != nil {
			continue
		}
		ended++
	}
	return ended
}

func (c *Core) fireDueWakes(ctx context.Context, now time.Time) {
	due, err := c.Store.DueWakes(now)
	if err != nil {
		return
	}
	for _, wake := range due {
		at, err := time.Parse(time.RFC3339, wake.At)
		if err != nil {
			continue
		}
		if wake.Watching() && c.isJudging(wake.ID) {
			continue
		}
		busy := ""
		if wake.Watching() {
			busy = c.watchBusy(wake)
		}
		next := c.nextFire(wake, at, now)
		late := lateness(at, now, wake.ThresholdMin)
		if err := c.Store.Tx(func(tx *store.Store) error {
			fired, err := tx.FireWake(wake.ID, at, next)
			if err != nil {
				return err
			}
			if !fired {
				return errNotLanded
			}
			payload := map[string]any{"wake": wake.ID, "kind": string(wake.Kind),
				"at": wake.At, "every": wake.Every, "late": late,
				"trigger": wake.Trigger != "", "next": store.Stamp(next)}
			if wake.Watching() {
				payload["watch"] = true
			}
			if busy != "" {
				payload["busy"] = busy
			}
			return tx.Append(EventWakeFired, store.EventIDs{TaskID: wake.TaskID}, payload)
		}); err != nil {
			continue
		}
		if wake.Watching() {
			if busy == "" {
				c.fireWatch(wake, at)
			}
			continue
		}
		c.appendItem(c.loopChannel(), prompts.LoopWake(wake.ID, string(wake.Kind),
			prompts.InZone(at, c.ownerZone()).Format(prompts.MomentFormat),
			wake.Every, late, wake.Trigger, wake.Prompt), c.wakeGoal(wake))

		c.Start(wake.TaskID)
	}
}

// wakeGoal is the goal of a task a run opens on this wake's fire: the title of
// the ledger entry the wake names, or else the wake's prompt.
func (c *Core) wakeGoal(wake store.Wake) string {
	if id := strings.TrimSpace(wake.EntryID); id != "" {
		if entry, err := c.Store.GetEntry(id); err == nil && strings.TrimSpace(entry.Title) != "" {
			return entry.Title
		}
	}
	return wake.Prompt
}

func (c *Core) nextFire(wake store.Wake, at, now time.Time) time.Time {
	every, err := everyDuration(wake.Every)
	if err != nil || every <= 0 {
		return time.Time{}
	}
	zone := c.ownerZone()
	next := advance(at, every, zone)
	for !next.After(now) {
		next = advance(next, every, zone)
	}
	return next
}

func advance(at time.Time, every time.Duration, zone string) time.Time {
	if every%(24*time.Hour) == 0 {
		days := int(every / (24 * time.Hour))
		return prompts.InZone(at, zone).AddDate(0, 0, days)
	}
	return at.Add(every)
}

func lateness(at, now time.Time, thresholdMin int) string {
	behind := now.Sub(at)
	allowed := WakeGrace
	if minutes := time.Duration(thresholdMin) * time.Minute; minutes > allowed {
		allowed = minutes
	}
	if behind <= allowed {
		return ""
	}
	return behind.Round(time.Minute).String()
}

func (c *Core) wakeTime(stamp string) string {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return prompts.InZone(at, c.ownerZone()).Format(prompts.MomentFormat)
}

func wakeKind(word string) (store.WakeKind, error) {
	switch store.WakeKind(word) {
	case store.WakeCadence, store.WakeClock, store.WakeExact:
		return store.WakeKind(word), nil
	}
	return "", fmt.Errorf("a wake is cadence, clock or exact, and this one said %q", word)
}

func everyDuration(every string) (time.Duration, error) {
	every = strings.TrimSpace(every)
	if every == "" {
		return 0, nil
	}
	if days, err := strconv.Atoi(strings.TrimSuffix(every, "d")); err == nil &&
		strings.HasSuffix(every, "d") && days > 0 {
		return time.Duration(days) * 24 * time.Hour, nil
	}
	interval, err := time.ParseDuration(every)
	if err != nil || interval <= 0 {
		return 0, fmt.Errorf("every is %q, which is not an interval this reads; it "+
			"reads a duration like 30m, 2h, 24h or 7d", every)
	}
	return interval, nil
}
