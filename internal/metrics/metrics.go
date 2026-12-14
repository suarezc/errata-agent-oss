package metrics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
	"errata-agent/internal/vault"
)

const SummaryChars = 140

type Task struct {
	ID     string `json:"id"`
	Goal   string `json:"goal"`
	Status string `json:"status"`

	CreatedAt string `json:"createdAt"`
	ClosedAt  string `json:"closedAt,omitempty"`
	WallMs    int64  `json:"wallMs"`

	Commit string `json:"commit,omitempty"`

	Label     string `json:"label,omitempty"`
	Condition string `json:"condition,omitempty"`

	Calls       int            `json:"calls"`
	CallsByRole map[string]int `json:"callsByRole"`
	ToolCalls   int            `json:"toolCalls"`
	Actions     int            `json:"actions"`

	KeyPresses int `json:"keyPresses"`

	SingleKeyPresses int `json:"singleKeyPresses"`
	Typed            int `json:"typed"`
	Looks            int `json:"looks"`

	Steps       int            `json:"steps"`
	StepsByKind map[string]int `json:"stepsByKind"`

	VaultRequests VaultRequests `json:"vaultRequests"`

	Logins Logins `json:"logins"`

	FoundBy map[string]int `json:"foundBy"`

	Tools        map[string]int `json:"tools"`
	BrowserTools map[string]int `json:"browserTools"`

	Credentials     map[string]int            `json:"credentials"`
	CredentialKinds map[string]map[string]int `json:"credentialKinds,omitempty"`

	Spelled []Spelled `json:"spelled,omitempty"`

	Recipes Recipes `json:"recipes"`

	Addressed Addressed `json:"addressed"`

	StalledClosed bool `json:"stalledClosed,omitempty"`

	Unexpressed int `json:"unexpressed"`

	InputTokens  int     `json:"inputTokens"`
	CachedTokens int     `json:"cachedTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUsd"`

	SpendByRole map[string]Spend `json:"spendByRole"`

	Waste Waste `json:"waste"`

	WallSplit   WallSplit `json:"wallSplit"`
	StepsDetail []Step    `json:"stepsDetail"`

	Ledger *Ledger `json:"ledger,omitempty"`
}

func (t Task) ClosedClean() bool { return t.Status == "closed" && !t.StalledClosed }

func (t Task) StatusLine() string {
	if t.StalledClosed {
		return t.Status + " (stalled)"
	}
	return t.Status
}

type VaultRequests struct {
	Asked   int `json:"asked"`
	Filled  int `json:"filled"`
	Refused int `json:"refused"`
}

type Logins struct {
	Refused int `json:"refused"`
}

type Recipes struct {
	Hinted int `json:"hinted"`
}

type Addressed struct {
	Actions int   `json:"actions"`
	Found   int   `json:"found"`
	MS      int64 `json:"ms"`
}

type WallSplit struct {
	Model int64 `json:"model"`

	Browser int64 `json:"browser"`

	Tools int64 `json:"tools"`

	Dispatch int64 `json:"dispatch"`

	Other int64 `json:"other"`
}

type Step struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Calls   int    `json:"calls"`
	Actions int    `json:"actions"`
	WallMs  int64  `json:"wallMs"`
	Summary string `json:"summary,omitempty"`

	ClaimedAt  string `json:"claimedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

type Ledger struct {
	Site   string  `json:"site,omitempty"`
	Passed int     `json:"passed"`
	Total  int     `json:"total"`
	Checks []Check `json:"checks"`
}

type Check struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Want   string `json:"want"`
	Got    string `json:"got"`
	Passed bool   `json:"passed"`
}

func (l Ledger) Counted() Ledger {
	l.Passed, l.Total = 0, 0
	for _, check := range l.Checks {
		l.Total++
		if check.Passed {
			l.Passed++
		}
	}
	return l
}

func (l Ledger) Empty() bool { return len(l.Checks) == 0 }

func (l *Ledger) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var checks []Check
		if err := json.Unmarshal(trimmed, &checks); err != nil {
			return err
		}
		*l = Ledger{Checks: checks}.Counted()
		return nil
	}
	type plain Ledger
	var value plain
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return err
	}
	*l = Ledger(value)
	return nil
}

func ForTask(db *store.Store, taskID string) (Task, error) {
	task, err := db.GetTask(taskID)
	if err != nil {
		return Task{}, err
	}
	steps, err := db.ListSteps(taskID)
	if err != nil {
		return Task{}, err
	}
	events, err := db.EventsForTask(taskID)
	if err != nil {
		return Task{}, err
	}
	usage, err := core.UsageOf(db, taskID)
	if err != nil {
		return Task{}, err
	}
	return count(db, task, steps, events, usage), nil
}

func ForTasks(db *store.Store, ids []string) ([]Task, error) {
	out := make([]Task, 0, len(ids))
	for _, id := range ids {
		task, err := ForTask(db, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}

func SpanOfEntry(db *store.Store, entryID string) (string, error) {
	entry, err := db.GetEntry(strings.TrimSpace(entryID))
	if err != nil {
		return "", fmt.Errorf("%w: %s", store.ErrNotFound, err)
	}
	if strings.TrimSpace(entry.TaskID) == "" {
		return "", fmt.Errorf("%w: ledger entry %q was written in no span",
			store.ErrNotFound, entry.ID)
	}
	return entry.TaskID, nil
}

func ForEntry(db *store.Store, entryID string) (Task, error) {
	span, err := SpanOfEntry(db, entryID)
	if err != nil {
		return Task{}, err
	}
	return ForTask(db, span)
}

type Options struct {
	Since time.Time
	Until time.Time

	Task string

	Entry string
}

func All(db *store.Store, opts Options) ([]Task, error) {
	if entry := strings.TrimSpace(opts.Entry); entry != "" {
		task, err := ForEntry(db, entry)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return []Task{}, nil
			}
			return nil, err
		}
		return []Task{task}, nil
	}
	if strings.TrimSpace(opts.Task) != "" {
		return ForTasks(db, []string{strings.TrimSpace(opts.Task)})
	}
	tasks, err := db.ListTasks()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		at, known := ParseTime(task.CreatedAt)
		if known && !opts.Since.IsZero() && at.Before(opts.Since) {
			continue
		}
		if known && !opts.Until.IsZero() && at.After(opts.Until) {
			continue
		}
		ids = append(ids, task.ID)
	}
	out, err := ForTasks(db, ids)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func count(db *store.Store, task store.Task, steps []store.Step,
	events []store.Event, usage core.Usage) Task {

	status := string(task.Status)
	if projected, _, err := core.Openness(db, task, time.Now()); err == nil {
		status = string(projected)
	}
	out := Task{
		ID: task.ID, Goal: task.Goal, Status: status,
		CreatedAt:   task.CreatedAt,
		CallsByRole: map[string]int{}, StepsByKind: map[string]int{},
		SpendByRole: map[string]Spend{},
		FoundBy:     map[string]int{}, Tools: map[string]int{},
		BrowserTools: map[string]int{}, Credentials: map[string]int{},
		CredentialKinds: map[string]map[string]int{},
	}
	if task.ClosedAt != nil {
		out.ClosedAt = *task.ClosedAt
	} else if status == string(store.TaskClosed) {

		out.ClosedAt = lastWordAt(db, task.ID)
	}
	out.WallMs = wallOf(task, out.ClosedAt, events)
	out.Commit = commitOf(db, task.ID)

	out.ToolCalls = usage.Total.ToolCalls
	out.Actions = usage.Total.Actions
	out.InputTokens = usage.Total.InputTokens
	out.CachedTokens = usage.Total.CacheReadTokens
	out.OutputTokens = usage.Total.OutputTokens

	byStep := map[string]store.Step{}
	for _, step := range steps {
		byStep[step.ID] = step
		out.Steps++
		out.StepsByKind[string(step.Kind)]++
	}
	out.CostUSD = usage.CostUSD()
	for _, row := range usage.Steps {
		if row.StepID == "" {
			continue
		}
		detail := Step{
			ID: row.StepID, Kind: row.Kind, Title: row.Title, Status: row.Status,
			Calls: row.ModelCalls, Actions: row.Actions, WallMs: row.WallMs,
		}
		if step, found := byStep[row.StepID]; found {
			detail.Summary = clip(step.Summary, SummaryChars)
			detail.ClaimedAt, detail.FinishedAt = when(step.ClaimedAt), when(step.FinishedAt)
		}
		out.StepsDetail = append(out.StepsDetail, detail)
	}

	split := &splitter{stepWall: map[string]int64{}}
	for _, step := range steps {
		split.stepWall[step.ID] = step.Usage.WallMs
	}
	waste := newWaster()
	used := newUses(steps)
	for _, event := range events {
		read(&out, split, waste, used, event)
	}
	used.finish(&out)
	out.WallSplit = split.finish(out.WallMs)
	out.Waste = waste.finish(&out)
	return out
}

func read(out *Task, split *splitter, waste *waster, used *uses, event store.Event) {
	payload := decode(event.Payload)
	switch event.Type {
	case runner.EventRequestCompleted:
		out.Calls++
		out.CallsByRole[text(payload["role"])]++
		out.spent(text(payload["role"]), text(payload["model"]),
			int(whole(payload["inputTokens"])), int(whole(payload["cachedTokens"])),
			int(whole(payload["outputTokens"])))
		split.model += whole(payload["durationMs"])
		split.inStep(event, whole(payload["durationMs"]), 0)

	case runner.EventBrowserIntent:
		tool, detail := text(payload["tool"]), text(payload["detail"])
		waste.hand(stepOf(event), tool, detail)
		used.intent(out, stepOf(event), tool, detail)
		switch tool {
		case schema.LocatorPress:
			out.KeyPresses++
		case schema.LocatorType, schema.LocatorFill:
			out.Typed++
		case schema.LookTool:
			out.Looks++
		}

	case runner.EventBrowserWaited:
		split.waited(event, whole(payload["ms"]))

	case runner.EventBrowserResult:
		split.browser += whole(payload["durationMs"])
		split.inStep(event, 0, whole(payload["durationMs"]))
		waste.result(stepOf(event), text(payload["outcome"]), text(payload["mismatch"]))
		out.found(payload)

	case runner.EventToolCalled:
		used.tool(out, text(payload["tool"]))

	case runner.EventCredentialUsed:
		used.credential(out, stepOf(event), text(payload["integration"]))

	case runner.EventRecipeHinted:
		out.Recipes.Hinted++

	case runner.EventBrowserAddressed:
		out.Addressed.Actions++
		out.Addressed.Found += int(whole(payload["found"]))
		out.Addressed.MS += whole(payload["ms"])

	case runner.EventRequestFailed:
		waste.failed(text(payload["reason"]), text(payload["class"]))

	case core.EventTaskStalledClosed:
		out.StalledClosed = true

	case runner.EventUnexpressed:
		out.Unexpressed++

	case vault.EventRequested:
		out.VaultRequests.Asked++

	case vault.EventFilled:
		out.VaultRequests.Filled++

	case vault.EventRefused:
		out.VaultRequests.Refused++

	case runner.EventCredentialRefused:
		out.Logins.Refused++

	case runner.EventStepClaimed:
		split.claimed(event.At)

	case runner.EventStepFinished:
		split.finished(event.At)
	}
}

func (t *Task) found(payload map[string]any) {
	by := text(payload["foundBy"])
	if by == "" {
		by = text(payload["resolvedBy"])
	}
	if by == "" {
		return
	}
	if connection := text(payload["connection"]); connection != "" {
		by += "/" + connection
	}
	t.FoundBy[by]++
}

type splitter struct {
	model    int64
	browser  int64
	dispatch int64

	stepWall map[string]int64

	perStepModel   map[string]int64
	perStepBrowser map[string]int64
	perStepWaited  map[string]int64

	lastFinished string
}

func (s *splitter) inStep(event store.Event, model, browser int64) {
	if event.StepID == nil || *event.StepID == "" {
		return
	}
	if s.perStepModel == nil {
		s.perStepModel, s.perStepBrowser = map[string]int64{}, map[string]int64{}
	}
	s.perStepModel[*event.StepID] += model
	s.perStepBrowser[*event.StepID] += browser
}

func (s *splitter) waited(event store.Event, ms int64) {
	if ms <= 0 {
		return
	}
	s.dispatch += ms
	if event.StepID == nil || *event.StepID == "" {
		return
	}
	if s.perStepWaited == nil {
		s.perStepWaited = map[string]int64{}
	}
	s.perStepWaited[*event.StepID] += ms
}

func (s *splitter) claimed(at string) {
	if s.lastFinished == "" {
		return
	}
	if gap := between(s.lastFinished, at); gap > 0 {
		s.dispatch += gap
	}
	s.lastFinished = ""
}

func (s *splitter) finished(at string) { s.lastFinished = at }

func (s *splitter) finish(wall int64) WallSplit {
	out := WallSplit{Model: s.model, Browser: s.browser, Dispatch: s.dispatch}
	for id, spent := range s.stepWall {
		rest := spent - s.perStepModel[id] - s.perStepBrowser[id] - s.perStepWaited[id]
		if rest > 0 {
			out.Tools += rest
		}
	}
	accounted := out.Model + out.Browser + out.Tools + out.Dispatch
	if wall > accounted {
		out.Other = wall - accounted
	}
	return out
}

func merged(intervals [][2]time.Time) int64 {
	if len(intervals) == 0 {
		return 0
	}
	sort.Slice(intervals, func(i, j int) bool { return intervals[i][0].Before(intervals[j][0]) })
	var total int64
	from, to := intervals[0][0], intervals[0][1]
	for _, interval := range intervals[1:] {
		if interval[0].After(to) {
			total += to.Sub(from).Milliseconds()
			from, to = interval[0], interval[1]
			continue
		}
		if interval[1].After(to) {
			to = interval[1]
		}
	}
	return total + to.Sub(from).Milliseconds()
}

func wallOf(task store.Task, closed string, events []store.Event) int64 {
	from, ok := ParseTime(task.CreatedAt)
	if !ok {
		return 0
	}
	last := task.CreatedAt
	if strings.TrimSpace(closed) != "" {
		last = closed
	} else if len(events) > 0 {
		last = events[len(events)-1].At
	}
	to, ok := ParseTime(last)
	if !ok || !to.After(from) {
		return 0
	}
	return to.Sub(from).Milliseconds()
}

func commitOf(db *store.Store, taskID string) string {
	turns, err := turnlog.Read(db.DataDir(), turnlog.TaskPath(taskID))
	if err != nil {
		return ""
	}
	for _, turn := range turns {
		if turn.Commit != "" {
			return turn.Commit
		}
	}
	return ""
}

func decode(raw []byte) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil || payload == nil {
		return map[string]any{}
	}
	return payload
}

func text(value any) string {
	held, _ := value.(string)
	return held
}

func whole(value any) int64 {
	switch held := value.(type) {
	case float64:
		return int64(held)
	case int64:
		return held
	case int:
		return int64(held)
	}
	return 0
}

func stepOf(event store.Event) string {
	if event.StepID == nil {
		return ""
	}
	return *event.StepID
}

func when(at *string) string {
	if at == nil {
		return ""
	}
	return *at
}

func between(from, to string) int64 {
	start, ok := ParseTime(from)
	end, okEnd := ParseTime(to)
	if !ok || !okEnd || !end.After(start) {
		return 0
	}
	return end.Sub(start).Milliseconds()
}

func ParseTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339,
		"2006-01-02T15:04", "2006-01-02"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

func clip(value string, n int) string {
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return strings.TrimSpace(string(runes[:n])) + "…"
}

func lastWordAt(db *store.Store, taskID string) string {
	artifacts, err := db.ListArtifacts(taskID)
	if err != nil {
		return ""
	}
	at := ""
	for _, artifact := range artifacts {
		switch artifact.Kind {
		case store.KindAnswer, store.KindMessage:
			at = artifact.CreatedAt
		}
	}
	return at
}
