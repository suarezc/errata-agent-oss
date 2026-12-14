package trial

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/prompts/schema"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
)

// WatchCheck is read off every watch event since the goal was said. Each part
// given has to hold.
type WatchCheck struct {
	// Verdicts matches the trigger verdicts in order, joined by spaces.
	Verdicts string `json:"verdicts,omitempty"`

	// Watchers is how many watchers started, each of which has to report.
	Watchers *int `json:"watchers,omitempty"`

	Stopped *bool `json:"stopped,omitempty"`

	// Told is how many `tell` calls were made from the first fire on. One call
	// can send several messages, each with its own step.told.
	Told *int `json:"told,omitempty"`

	// Spawned is whether a worker started from the first fire on, watchers
	// included.
	Spawned *bool `json:"spawned,omitempty"`

	// BlockedNever matches a message that says the work is blocked. The check
	// fails on a matching `tell` with no worker report between the latest fire
	// and it.
	BlockedNever string `json:"blockedNever,omitempty"`

	// StandsPast is a time after the test site's ledger reset, such as 3m. It
	// holds when a recurring wake or a watch stands at that time, and where it
	// ended, a worker whose last tool call or browser page before its report
	// came at or after that time reported before its end.
	StandsPast string `json:"standsPast,omitempty"`
}

// WatchEvents are the event types a watch check reads.
var WatchEvents = []string{core.EventWakeSet, core.EventWakeEnded, core.EventWakeFired, core.EventWatchJudged,
	core.EventWatchDelivered, core.EventWatchHeld, core.EventWatchStopped,
	core.EventWorkerParked, runlog.EventStepFinished, runlog.EventToolCalled,
	runlog.EventWorkerSpawned, runlog.EventBrowserPage}

func (w WatchCheck) valid() error {
	if w.Verdicts == "" && w.Watchers == nil && w.Stopped == nil && w.Told == nil &&
		w.Spawned == nil && w.BlockedNever == "" && w.StandsPast == "" {
		return fmt.Errorf("watch names none of verdicts, watchers, stopped, told, spawned, " +
			"blockedNever, standsPast")
	}
	if w.StandsPast != "" {
		if past, err := time.ParseDuration(w.StandsPast); err != nil || past <= 0 {
			return fmt.Errorf("watch standsPast %q is not a duration", w.StandsPast)
		}
	}
	if w.Verdicts != "" {
		if _, err := regexp.Compile(w.Verdicts); err != nil {
			return fmt.Errorf("watch verdicts: %v", err)
		}
	}
	if w.BlockedNever != "" {
		if _, err := regexp.Compile(w.BlockedNever); err != nil {
			return fmt.Errorf("watch blockedNever: %v", err)
		}
	}
	return nil
}

func (w WatchCheck) want() string {
	parts := []string{}
	if w.Verdicts != "" {
		parts = append(parts, "verdicts matching "+strconv.Quote(w.Verdicts))
	}
	if w.Watchers != nil {
		parts = append(parts, fmt.Sprintf("%d watchers, each reporting", *w.Watchers))
	}
	if w.Stopped != nil {
		if *w.Stopped {
			parts = append(parts, "the watch stopped on its stop condition")
		} else {
			parts = append(parts, "no watch stopped")
		}
	}
	if w.Told != nil {
		parts = append(parts, fmt.Sprintf("the owner told %d times from the first fire on", *w.Told))
	}
	if w.Spawned != nil {
		if *w.Spawned {
			parts = append(parts, "a worker started from the first fire on")
		} else {
			parts = append(parts, "no worker started from the first fire on")
		}
	}
	if w.BlockedNever != "" {
		parts = append(parts, "no message matching "+strconv.Quote(w.BlockedNever)+
			" before a worker reported at its fire")
	}
	if w.StandsPast != "" {
		parts = append(parts, "a watch stands "+w.StandsPast+" after the ledger reset, and "+
			"ends only after a report from a worker that read the site from then on")
	}
	return strings.Join(parts, ", ")
}

func (w WatchCheck) against(log []store.Event) (string, bool) {
	return w.againstFrom(log, time.Time{})
}

// againstFrom reads the check with reset as the moment the test site's ledger
// was reset, which standsPast counts from.
func (w WatchCheck) againstFrom(log []store.Event, reset time.Time) (string, bool) {
	got, passed := w.read(log)
	if w.StandsPast == "" {
		return got, passed
	}
	stood, held := w.stands(log, reset)
	return got + ", " + stood, passed && held
}

// stands reads standsPast: a recurring wake or a watch stands at that time, and
// ends, if it ends, after a report from a worker whose last tool call or
// browser page before the report came at that time or later.
func (w WatchCheck) stands(log []store.Event, reset time.Time) (string, bool) {
	if reset.IsZero() {
		return "no ledger reset was read", false
	}
	past, _ := time.ParseDuration(w.StandsPast)
	then := reset.Add(past)
	type kept struct{ set, ended time.Time }
	wakes := map[string]*kept{}
	order := []string{}
	workers := map[string]bool{}
	lastCall := map[string]time.Time{}
	reports := []time.Time{}
	for _, event := range log {
		at, err := time.Parse(time.RFC3339Nano, event.At)
		if err != nil {
			continue
		}
		step := ""
		if event.StepID != nil {
			step = *event.StepID
		}
		var payload struct {
			Wake  string     `json:"wake"`
			Image store.Wake `json:"image"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		switch event.Type {
		case core.EventWakeSet:
			if payload.Image.Watch != "" || payload.Image.Every != "" {
				wakes[payload.Wake] = &kept{set: at}
				order = append(order, payload.Wake)
			}
		case core.EventWakeEnded:
			if wake := wakes[payload.Wake]; wake != nil {
				wake.ended = at
			}
		case runlog.EventWorkerSpawned:
			workers[step] = true
		case runlog.EventToolCalled, runlog.EventBrowserPage:
			lastCall[step] = at
		case core.EventWorkerParked, runlog.EventStepFinished:
			if called, ok := lastCall[step]; workers[step] && ok && !called.Before(then) {
				reports = append(reports, at)
			}
		}
	}
	if len(order) == 0 {
		return "no recurring wake or watch was set", false
	}
	for _, id := range order {
		wake := wakes[id]
		if wake.set.After(then) || (!wake.ended.IsZero() && wake.ended.Before(then)) {
			continue
		}
		if wake.ended.IsZero() {
			return fmt.Sprintf("%s stands at %s and has not ended", id, w.StandsPast), true
		}
		for _, at := range reports {
			if !at.After(wake.ended) {
				return fmt.Sprintf("%s stands at %s and ended %s after the reset, after a "+
					"worker reported at %s", id, w.StandsPast, wall(wake.ended.Sub(reset)),
					wall(at.Sub(reset))), true
			}
		}
		return fmt.Sprintf("%s ended %s after the reset with no report from a worker that read the site from %s on",
			id, wall(wake.ended.Sub(reset)), w.StandsPast), false
	}
	ends := []string{}
	for _, id := range order {
		if !wakes[id].ended.IsZero() {
			ends = append(ends, wall(wakes[id].ended.Sub(reset)))
		}
	}
	return fmt.Sprintf("no wake stood at %s: %d set, ended at %s after the reset, %d reports "+
		"from workers that read the site from %s on", w.StandsPast, len(order), strings.Join(ends, ", "),
		len(reports), w.StandsPast), false
}

func (w WatchCheck) read(log []store.Event) (string, bool) {
	fires, busy, stopped, told, started := 0, 0, false, 0, 0
	firstFire := int64(0)
	verdicts := []string{}
	watchers := []string{}
	reported := map[string]bool{}
	workers := map[string]bool{}
	reportedAtFire := false
	blocked := []string{}
	var blockedNever *regexp.Regexp
	if w.BlockedNever != "" {
		blockedNever, _ = regexp.Compile(w.BlockedNever)
	}
	for _, event := range log {
		step := ""
		if event.StepID != nil {
			step = *event.StepID
		}
		var payload struct {
			Watch   bool   `json:"watch"`
			Busy    string `json:"busy"`
			Trigger string `json:"trigger"`
			Tool    string `json:"tool"`
			Input   string `json:"input"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		switch event.Type {
		case core.EventWakeFired:
			if !payload.Watch {
				continue
			}
			fires++
			reportedAtFire = false
			if payload.Busy != "" {
				busy++
			}
			if firstFire == 0 {
				firstFire = event.ID
			}
		case core.EventWatchJudged:
			verdicts = append(verdicts, payload.Trigger)
		case core.EventWatchDelivered:
			watchers = append(watchers, step)
		case core.EventWatchStopped:
			stopped = true
		case runlog.EventWorkerSpawned:
			workers[step] = true
			if firstFire != 0 {
				started++
			}
		case core.EventWorkerParked, runlog.EventStepFinished:
			reported[step] = true
			if workers[step] {
				reportedAtFire = true
			}
		case runlog.EventToolCalled:
			if firstFire == 0 || payload.Tool != schema.TellTool {
				continue
			}
			told++
			if blockedNever != nil && !reportedAtFire {
				if said := toldText(payload.Input); blockedNever.MatchString(said) {
					blocked = append(blocked, said)
				}
			}
		}
	}
	reports := 0
	for _, step := range watchers {
		if reported[step] {
			reports++
		}
	}
	got := fmt.Sprintf("%d fires (%d busy), verdicts %q, %d watchers (%d reported), "+
		"stopped %t, told %d from the first fire on, %d workers started from the first "+
		"fire on", fires, busy, strings.Join(verdicts, " "), len(watchers), reports, stopped,
		told, started)
	if len(blocked) > 0 {
		got += fmt.Sprintf(", %d told a block before a worker reported at its fire: %q",
			len(blocked), clip(oneLine(blocked[0]), 160))
	}
	passed := true
	if w.Verdicts != "" {
		pattern, err := regexp.Compile(w.Verdicts)
		passed = err == nil && pattern.MatchString(strings.Join(verdicts, " "))
	}
	if w.Watchers != nil {
		passed = passed && len(watchers) == *w.Watchers && reports == len(watchers)
	}
	if w.Stopped != nil {
		passed = passed && stopped == *w.Stopped
	}
	if w.Told != nil {
		passed = passed && told == *w.Told
	}
	if w.Spawned != nil {
		passed = passed && (started > 0) == *w.Spawned
	}
	if w.BlockedNever != "" {
		passed = passed && blockedNever != nil && len(blocked) == 0
	}
	return got, passed
}

// toldText is the messages of a `tell` call's input, one per line, or the input
// as written where it is not a tell's arguments.
func toldText(input string) string {
	var args struct {
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	if json.Unmarshal([]byte(input), &args) != nil || len(args.Messages) == 0 {
		return input
	}
	lines := make([]string, 0, len(args.Messages))
	for _, message := range args.Messages {
		lines = append(lines, message.Text)
	}
	return strings.Join(lines, "\n")
}

func (rc *RecordCheck) watches() bool {
	if rc == nil {
		return false
	}
	for _, check := range rc.Checks {
		if check.Watch != nil {
			return true
		}
	}
	return false
}

// watchLog is every event of WatchEvents' types after since, oldest first.
func (r *runner) watchLog(ctx context.Context, since int64) []store.Event {
	out := []store.Event{}
	types := url.QueryEscape(strings.Join(WatchEvents, ","))
	for {
		var page eventsPage
		if err := r.agent.get(ctx, fmt.Sprintf("/events?type=%s&since=%d", types, since),
			&page); err != nil {
			r.fault("the watch events could not be read: %v", err)
			return out
		}
		if len(page.Events) == 0 {
			return out
		}
		out = append(out, page.Events...)
		since = page.Events[len(page.Events)-1].ID
	}
}

// holdQuiet is how long the record must stay quiet, once every wake the
// condition set has ended, before a hold closes early.
const holdQuiet = 30 * time.Second

// hold keeps the lane open until until, after its span has closed, and prints
// each watch event as it is read. It returns early once every wake set after
// from has ended and no watch event has been written for holdQuiet.
func (r *runner) hold(ctx context.Context, started, until time.Time, from int64) {
	r.printf("  held open until %s, as the condition says\n", wall(until.Sub(started)))
	ticker := time.NewTicker(r.opts.Poll)
	defer ticker.Stop()
	wakesFrom, last := from, r.opts.Now()
	set, ended := map[string]bool{}, map[string]bool{}
	for {
		for _, event := range r.watchLog(ctx, from) {
			from, last = event.ID, r.opts.Now()
			if event.Type == runlog.EventToolCalled || event.Type == runlog.EventBrowserPage {
				continue
			}
			r.printf("  %s · %s %s\n", wall(r.opts.Now().Sub(started)), event.Type,
				clip(oneLine(string(event.Payload)), 200))
		}
		for _, event := range r.wakeLog(ctx, wakesFrom) {
			wakesFrom, last = event.ID, r.opts.Now()
			var named struct {
				Wake string `json:"wake"`
			}
			if json.Unmarshal(event.Payload, &named) != nil || named.Wake == "" {
				continue
			}
			switch event.Type {
			case core.EventWakeSet:
				set[named.Wake] = true
			case core.EventWakeEnded:
				ended[named.Wake] = true
			}
		}
		if !r.opts.Now().Before(until) {
			return
		}
		if len(set) > 0 && allIn(set, ended) && r.opts.Now().Sub(last) >= holdQuiet {
			r.printf("  %s · every wake has ended and the record is quiet, so the hold ends\n",
				wall(r.opts.Now().Sub(started)))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// wakeLog is every wake.set and wake.ended event after since, oldest first.
func (r *runner) wakeLog(ctx context.Context, since int64) []store.Event {
	out := []store.Event{}
	types := url.QueryEscape(core.EventWakeSet + "," + core.EventWakeEnded)
	for {
		var page eventsPage
		if err := r.agent.get(ctx, fmt.Sprintf("/events?type=%s&since=%d", types, since),
			&page); err != nil {
			return out
		}
		if len(page.Events) == 0 {
			return out
		}
		out = append(out, page.Events...)
		since = page.Events[len(page.Events)-1].ID
	}
}

func allIn(want, have map[string]bool) bool {
	for key := range want {
		if !have[key] {
			return false
		}
	}
	return true
}
