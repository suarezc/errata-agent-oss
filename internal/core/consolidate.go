package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const (
	EventRolledUp = "record.rolled_up"

	EventConsolidateFailed = "record.rollup_failed"
)

const DayRenderVersion = 2

const RollupWindow = 7

const DayFormat = "2006-01-02"

func WeekTitle(sunday string) string { return "Week ending " + sunday }

const RollupChars = 60000

var dayPlumbing = []string{
	"request.completed", "request.failed", "tool.called", "turn.calls",
	"record.completed", "record.failed", "browser.result", "browser.intent",
	"browser.page", "browser.addressed", "browser.opened", "browser.kept",
	"browser.closed", "browser.reattached", "browser.warmed", "browser.yielded",
	"browser.held", "browser.released", "browser.waited", "browser.tabs_closed",
	"browser.copied", "browser.copy_failed", "browser.copies_removed",
	"browser.waiting", "browser.none",
	"page.opened", "access.derived", "plan.access", "plan.made", "replan.made",
	"replan.access_added", "recipe.hinted", "trip.captured", "site.notes_handed",
	"channel.delivered", "channel.read", "channel.sent", "channel.routed",
	"answer.composed", "answer.as_reported", "task.answered", "task.delivered",
	"work.begun", "step.told", "step.claimed", "step.compacted", "step.digested",
	"step.looped", "step.resumed", "slide.stuck", "run.ended_silent",
	"schema.unexpressed", "window.freezing", "window.squashed",
	"window.memo_composed", "window.memo_stale", "loop.said", "loop.joined",
	"loop.queued", "loop.followed", "box.minted", "box.ready", "box.leased",
	"box.orphan", "box.destroyed",
	"record.reconciled", "record.reconcile_failed", "sofar.written",
}

var documentWrites = []string{"preferences.", "standing.", "librarian.", "memory.",
	"onepager.", EventRolledUp, EventConsolidateFailed, EventWriterDropped}

func writesADocument(event store.Event) bool {
	if event.Type == store.EventStandingHandEdited {
		return false
	}
	for _, family := range documentWrites {
		if event.Type == family ||
			strings.HasSuffix(family, ".") && strings.HasPrefix(event.Type, family) {
			var payload struct {
				By string `json:"by"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			return payload.By != ByOwner
		}
	}
	return false
}

func onTheDay(event store.Event) bool {
	if slices.Contains(dayPlumbing, event.Type) || writesADocument(event) {
		return false
	}
	if event.Type == runner.EventArtifactCreated {
		var payload struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		return payload.Kind != string(store.KindEvidence)
	}
	return true
}

func (c *Core) ConsolidateDay(ctx context.Context, date string) (store.StandingDocument, error) {
	written, occ, err := c.consolidateDay(ctx, date)
	if err == nil && ShadowOn() {
		c.shadowAfter(ctx, occ)
	}
	return written, err
}

func (c *Core) consolidateDay(ctx context.Context, date string) (store.StandingDocument,
	occasion, error) {
	date = strings.TrimSpace(date)
	from, to, err := c.dayBounds(date)
	if err != nil {
		return store.StandingDocument{}, occasion{}, err
	}
	c.readBack()
	defer c.commitMemory("Day " + date)
	parts, err := c.dayRecord(from, to)
	if err != nil {
		return store.StandingDocument{}, occasion{}, err
	}
	occ := occasion{kind: store.KindDay, title: date, date: date,
		record: strings.Join(parts, ""), replay: c.beforeLatestDay(date)}
	written, err := c.atDesk(ctx, occ)
	return written, occ, err
}

func (c *Core) dayBounds(date string) (string, string, error) {
	place := time.UTC
	if zone := c.zone(); strings.TrimSpace(zone) != "" {
		if loaded, err := time.LoadLocation(zone); err == nil {
			place = loaded
		}
	}
	start, err := time.ParseInLocation(DayFormat, date, place)
	if err != nil {
		return "", "", fmt.Errorf("a day is a date like 2026-09-11, not %q", date)
	}
	return store.Stamp(start.UTC()), store.Stamp(start.AddDate(0, 0, 1).UTC()), nil
}

func (c *Core) dayRecord(from, to string) ([]string, error) {
	events, err := c.Store.EventsBetween(from, to, nil)
	if err != nil {
		return nil, err
	}
	events = c.Store.WithoutDoubles(events)
	zone := c.zone()
	var lines []string
	closed := map[string]bool{}
	for _, event := range events {
		if !onTheDay(event) {
			continue
		}
		var b strings.Builder
		var payload map[string]any
		_ = json.Unmarshal(event.Payload, &payload)
		at := prompts.Stamp(event.At, zone)
		id := fmt.Sprint(event.ID)
		cites := citesOf(event)
		switch event.Type {
		case store.MessageEvents.Inbound:
			fmt.Fprintf(&b, "<message from=\"owner\" event=%q at=%q%s>%s</message>\n",
				id, at, cites, oneLine(text(payload, "text")))
		case store.MessageEvents.Outbound:
			fmt.Fprintf(&b, "<message from=\"agent\" event=%q at=%q%s>%s</message>\n",
				id, at, cites, oneLine(text(payload, "text")))
		case EventTaskClosed, "task.cancelled":
			task := idOf(event.TaskID)
			if task == "" || closed[task] {
				continue
			}
			closed[task] = true
			c.writeSpan(&b, task, event.Type, at)

		case "proposal.accepted", "proposal.declined":
			word := "accepted"
			if event.Type == "proposal.declined" {
				word = "declined"
			}
			fmt.Fprintf(&b, "<decision event=%q at=%q%s what=%q>%s</decision>\n",
				id, at, cites, word, oneLine(text(payload, "action")))
		case "site.noted":
			fmt.Fprintf(&b, "<site at=%q%s host=%q kind=%q outcome=%q/>\n",
				at, cites, text(payload, "host"), text(payload, "taskType"),
				text(payload, "outcome"))
		default:
			fmt.Fprintf(&b, "<event type=%q at=%q%s>%s</event>\n",
				event.Type, at, cites, oneLine(string(event.Payload)))
		}
		if b.Len() > 0 {
			lines = append(lines, b.String())
		}
	}
	parts := sliceDay(lines, RollupChars)
	if len(parts) == 0 {
		return []string{"Nothing happened on this day."}, nil
	}
	return parts, nil
}

var citedDocument = regexp.MustCompile(`\b` + store.IDPattern("doc") + `\b`)

func sliceDay(lines []string, size int) []string {
	out, held := []string{}, 0
	var current strings.Builder
	for _, line := range lines {
		chars := len([]rune(line))
		if held > 0 && held+chars > size {
			out = append(out, current.String())
			current.Reset()
			held = 0
		}
		current.WriteString(line)
		held += chars
	}
	if held > 0 {
		out = append(out, current.String())
	}
	return out
}

func (c *Core) writeSpan(b *strings.Builder, taskID, eventType, at string) {
	task, err := c.Store.GetTask(taskID)
	if err != nil {
		return
	}
	fmt.Fprintf(b, "<span id=%q status=%q ended=%q>\n<ask>%s</ask>\n",
		task.ID, task.Status, at, oneLine(task.Goal))
	if answer, err := Answer(c.Store, task.ID); err == nil &&
		strings.TrimSpace(answer) != "" {
		fmt.Fprintf(b, "<answer>\n%s\n</answer>\n", strings.TrimSpace(answer))
	}
	b.WriteString("</span>\n")
}

func (c *Core) ConsolidateWeek(ctx context.Context, sunday string) (store.StandingDocument, error) {
	written, occ, err := c.consolidateWeek(ctx, sunday)
	if err == nil && ShadowOn() {
		c.shadowAfter(ctx, occ)
	}
	return written, err
}

func (c *Core) consolidateWeek(ctx context.Context, sunday string) (store.StandingDocument,
	occasion, error) {
	sunday = strings.TrimSpace(sunday)
	if _, _, err := c.dayBounds(sunday); err != nil {
		return store.StandingDocument{}, occasion{}, err
	}
	c.readBack()
	defer c.commitMemory(WeekTitle(sunday))
	days, err := c.daysOfWeek(sunday)
	if err != nil {
		return store.StandingDocument{}, occasion{}, err
	}
	blocks := []string{}
	for _, day := range days {
		blocks = append(blocks, fmt.Sprintf("<day date=%q>\n%s\n</day>\n", day.Title,
			strings.TrimSpace(day.Notes)))
	}
	record := strings.Join(blocks, "")
	if record == "" {
		record = "No day of this week was written up.\n"
	}
	occ := occasion{kind: store.KindWeek, title: WeekTitle(sunday), date: sunday,
		record: record, replay: c.beforeLatestDay(sunday)}
	written, err := c.atDesk(ctx, occ)
	return written, occ, err
}

func (c *Core) daysOfWeek(sunday string) ([]store.StandingDocument, error) {
	end, err := time.Parse(DayFormat, sunday)
	if err != nil {
		return nil, err
	}
	out := []store.StandingDocument{}
	for back := 6; back >= 0; back-- {
		title := end.AddDate(0, 0, -back).Format(DayFormat)
		day, err := c.Store.StandingByTitle(store.KindDay, title)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, day)
	}
	return out, nil
}

func (c *Core) writeRollupDocument(kind, title, notes, by string) (store.StandingDocument, error) {
	existing, err := c.Store.StandingByTitle(kind, title)
	var document store.StandingDocument
	if errors.Is(err, store.ErrNotFound) {
		err = c.Store.Tx(func(tx *store.Store) error {
			var err error
			document, err = tx.CreateStandingDocument(store.StandingInput{
				Title: title, Notes: notes, Kind: kind,
			})
			if err != nil {
				return err
			}
			if err := tx.Append(EventStandingCreated,
				store.EventIDs{StandingID: document.ID}, map[string]any{
					"id": document.ID, "title": document.Title, "kind": document.Kind,
					"by": by,
				}); err != nil {
				return err
			}
			return standingVersion(tx, document, "", by, []string{"notes"})
		})
		if err != nil {
			return store.StandingDocument{}, err
		}
		return document, nil
	}
	if err != nil {
		return store.StandingDocument{}, err
	}
	err = c.Store.Tx(func(tx *store.Store) error {
		var changed []string
		var err error
		document, changed, err = tx.UpdateStandingDocument(existing.ID,
			store.StandingUpdate{Notes: &notes})
		if err != nil || len(changed) == 0 {
			return err
		}
		return standingVersion(tx, document, "", by, changed)
	})
	if err != nil {
		return store.StandingDocument{}, err
	}
	return document, nil
}

func (c *Core) walkOnNewDay(ctx context.Context, now time.Time) {
	c.walkMu.Lock()
	walked := c.walkedDay
	c.walkMu.Unlock()
	if c.ownerDay(now) != walked {
		c.CatchUp(ctx, now)
	}
}

func (c *Core) CatchUp(ctx context.Context, now time.Time) bool {
	c.walkMu.Lock()
	if c.walking {
		c.walkMu.Unlock()
		return false
	}
	c.walking, c.walkedDay = true, c.ownerDay(now)
	c.walkMu.Unlock()
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		defer func() {
			c.walkMu.Lock()
			c.walking = false
			c.walkMu.Unlock()
		}()
		c.consolidate(ctx, now)
	}()
	return true
}

func (c *Core) consolidate(ctx context.Context, now time.Time) {
	if !c.profile.Consolidates {
		return
	}
	today, err := time.Parse(DayFormat, c.ownerDay(now))
	if err != nil {
		return
	}
	dates := make([]string, 0, RollupWindow)
	for back := RollupWindow; back >= 1; back-- {
		dates = append(dates, today.AddDate(0, 0, -back).Format(DayFormat))
	}
	from, _, err := c.dayBounds(today.AddDate(0, 0, -RollupWindow-6).Format(DayFormat))
	if err != nil {
		return
	}
	rolled, err := c.rolledSince(from)
	if err != nil {
		return
	}
	for _, date := range dates {
		if rolled.done(store.KindDay, date) {
			continue
		}
		if !rolled.seen(store.KindDay, date) && !c.dayHeldEvents(date) {
			continue
		}
		if _, err := c.ConsolidateDay(ctx, date); err != nil {
			c.walkFailed(store.KindDay, date, err)
		}
	}
	if rolled, err = c.rolledSince(from); err != nil {
		return
	}
	for _, date := range dates {
		if end, _ := time.Parse(DayFormat, date); end.Weekday() != time.Sunday ||
			rolled.weekDone(date) {
			continue
		}
		if days, err := c.daysOfWeek(date); err != nil || len(days) == 0 {
			continue
		}
		if _, err := c.ConsolidateWeek(ctx, date); err != nil {
			c.walkFailed(store.KindWeek, WeekTitle(date), err)
		}
	}
}

func (c *Core) beforeLatestDay(date string) bool {
	today, err := time.Parse(DayFormat, c.ownerDay(c.now()))
	if err != nil {
		return false
	}
	return date < today.AddDate(0, 0, -1).Format(DayFormat)
}

func (c *Core) walkFailed(kind, title string, err error) {
	_ = c.Store.Append(EventConsolidateFailed, store.EventIDs{}, map[string]any{
		"kind": kind, "for": title, "why": err.Error(), "by": "schedule",
	})
}

func (c *Core) dayHeldEvents(date string) bool {
	from, to, err := c.dayBounds(date)
	if err != nil {
		return false
	}
	events, err := c.Store.EventsBetween(from, to, nil)
	return err == nil && len(events) > 0
}

type rolledPass struct {
	id       int64
	complete bool
}

type rolledUps map[string]rolledPass

func rolledKey(kind, title string) string { return kind + "\x00" + title }

func (c *Core) rolledSince(from string) (rolledUps, error) {
	events, err := c.Store.EventsSince(from, []string{EventRolledUp}, 100_000)
	if err != nil {
		return nil, err
	}
	out := rolledUps{}
	for _, event := range events {
		var payload struct {
			Kind   string `json:"kind"`
			For    string `json:"for"`
			Render int    `json:"render"`
			Part   int    `json:"part"`
			Parts  int    `json:"parts"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil {
			continue
		}
		out[rolledKey(payload.Kind, payload.For)] = rolledPass{id: event.ID,
			complete: payload.Render == DayRenderVersion && payload.Part == payload.Parts}
	}
	return out, nil
}

func (r rolledUps) done(kind, title string) bool {
	return r[rolledKey(kind, title)].complete
}

func (r rolledUps) seen(kind, title string) bool {
	_, ok := r[rolledKey(kind, title)]
	return ok
}

func (r rolledUps) weekDone(sunday string) bool {
	week := r[rolledKey(store.KindWeek, WeekTitle(sunday))]
	if !week.complete {
		return false
	}
	end, err := time.Parse(DayFormat, sunday)
	if err != nil {
		return false
	}
	for back := 6; back >= 0; back-- {
		day := r[rolledKey(store.KindDay, end.AddDate(0, 0, -back).Format(DayFormat))]
		if day.complete && day.id > week.id {
			return false
		}
	}
	return true
}

func (c *Core) ownerDay(now time.Time) string {
	place := time.UTC
	if zone := c.zone(); strings.TrimSpace(zone) != "" {
		if loaded, err := time.LoadLocation(zone); err == nil {
			place = loaded
		}
	}
	return now.In(place).Format(DayFormat)
}

func text(payload map[string]any, key string) string {
	if value, ok := payload[key].(string); ok {
		return value
	}
	return ""
}

func citesOf(event store.Event) string {
	out := ""
	if task := idOf(event.TaskID); task != "" {
		out += fmt.Sprintf(" task=%q", task)
	}
	if artifact := idOf(event.ArtifactID); artifact != "" {
		out += fmt.Sprintf(" artifact=%q", artifact)
	}
	return out
}

func idOf(id *string) string {
	if id == nil {
		return ""
	}
	return strings.TrimSpace(*id)
}
