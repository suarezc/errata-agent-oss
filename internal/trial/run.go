package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/metrics"
	"errata-agent/internal/notify"

	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

const (
	DefaultPoll = 5 * time.Second

	DefaultWait = 20 * time.Minute

	StallGrace = 5 * time.Minute

	RecordsSubdir = "trials"

	DefaultOut = "data/" + RecordsSubdir

	RowsFile = "rows.md"

	AnswerPreview = 600

	MidTurnAfter = 1500 * time.Millisecond

	SpanWait = 5 * time.Minute
)

type Options struct {
	Server string
	Token  string

	Label string

	Out string

	Wait time.Duration

	Poll time.Duration

	MidTurnAfter time.Duration

	Keep bool

	Root string

	Public string

	Site string

	Stdout io.Writer

	HTTP *http.Client

	Now func() time.Time
}

func (o Options) with() Options {
	if o.Server == "" {
		o.Server = DefaultServer
	}
	if o.Token == "" {
		o.Token = DefaultToken
	}
	if o.Out == "" {
		o.Out = DefaultOut
	}
	if o.Wait <= 0 {
		o.Wait = DefaultWait
	}
	if o.Poll <= 0 {
		o.Poll = DefaultPoll
	}
	if o.MidTurnAfter <= 0 {
		o.MidTurnAfter = MidTurnAfter
	}
	if o.Root == "" {
		o.Root = "."
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Public == "" {
		o.Public = PublicURL()
	}
	o.Site = SiteOr(o.Site)
	return o
}

func Run(ctx context.Context, opts Options, trials []Trial) ([]Record, error) {
	opts = opts.with()
	if len(trials) == 0 {
		return nil, errors.New("no trials to run")
	}
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		return nil, err
	}
	agent := newClient(opts.Server, opts.Token, opts.HTTP)
	var status Status
	if err := agent.get(ctx, "/status", &status); err != nil {
		return nil, fmt.Errorf("the agent at %s did not answer: %w", opts.Server, err)
	}
	r := &runner{opts: opts, agent: agent, status: status}
	r.printf("errata-agent trial · %s · %s · %s\n",
		opts.Server, status.Label, status.Settings.Line())
	if opts.Label != "" {
		r.printf("label: %s\n", opts.Label)
	}
	if opts.Public != "" {
		r.printf("test site: %s → %s (the browser's address; the ledger is read locally)\n",
			opts.Site, opts.Public)
	} else if opts.Site != TestsiteLocal {
		r.printf("test site: %s (the ledger is read here)\n", opts.Site)
	}

	records := make([]Record, 0, len(trials))
	for _, t := range trials {
		record, err := r.one(ctx, t)
		if err != nil {
			record.Name, record.Goal, record.Status = t.Name, t.Goal, StatusError
			record.Infra = append(slices.Clone(r.faults), "the condition could not be run: "+err.Error())
			record.Server = status
			started := opts.Now()
			if at, err := time.Parse(time.RFC3339, record.StartedAt); err == nil {
				started = at
			}
			record.StartedAt = started.Format(time.RFC3339)
			r.printf("%s · error · %v\n", t.Name, err)
			// The gate reads this record to run the condition again.
			if err := r.write(record, started); err != nil {
				r.printf("%s · the record could not be written: %v\n", t.Name, err)
			}
			records = append(records, record)
			if ctx.Err() != nil {
				return records, ctx.Err()
			}
			continue
		}

		if record.Race != nil && !record.Race.Took() && ctx.Err() == nil {
			r.printf("%s · the race did not take; asking it once more\n", t.Name)
			if again, err := r.one(ctx, t); err == nil {
				record = again
			} else {
				r.printf("%s · the second asking could not be made: %v\n", t.Name, err)
			}
		}
		records = append(records, record)
	}
	r.printf("\n%d trial(s), %s\n", len(records), opts.Out)
	for _, record := range records {
		r.printf("%s\n", record.Line())
	}
	for _, record := range records {
		if record.Answer == nil {
			continue
		}
		r.printf("\n--- %s ---\n%s\n", record.Name,
			clip(record.Answer.Body, AnswerPreview))
	}
	return records, nil
}

type runner struct {
	opts   Options
	agent  *client
	status Status

	talk *ownerTalk

	faults []string
}

// faultsMost caps the faults filed on one record: the watch loop can meet the
// same failure on every poll.
const faultsMost = 20

// fault prints what failed outside the agent and files it on the record, once
// per distinct line.
func (r *runner) fault(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if len(r.faults) >= faultsMost || slices.Contains(r.faults, line) {
		return
	}
	r.faults = append(r.faults, line)
	r.printf("  %s\n", line)
}

func (r *runner) printf(format string, args ...any) {
	fmt.Fprintf(r.opts.Stdout, format, args...)
}

func (r *runner) one(ctx context.Context, t Trial) (Record, error) {
	started := r.opts.Now()

	t.Goal = forBrowser(t.Goal, r.opts.Site, r.opts.Public)
	r.talk = newOwnerTalk(t.Goal)
	r.faults = nil
	record := Record{
		Name: t.Name, Goal: t.Goal, Label: r.opts.Label, Server: r.status,
		NotBefore: t.NotBefore, StartedAt: started.Format(time.RFC3339),
	}

	var reset time.Time
	if err := t.Ledger.Forget(ctx, r.opts.HTTP, r.opts.Site); err != nil {
		r.fault("the test site's ledger could not be reset: %v", err)
	} else {
		reset = r.opts.Now()
	}
	sourceIDs := []string{}
	for _, source := range t.Sources {
		body, filename, err := source.body(r.opts.Root)
		if err != nil {
			return record, err
		}
		body = forBrowser(body, r.opts.Site, r.opts.Public)
		var made store.Artifact
		err = r.agent.post(ctx, "/sources", map[string]string{
			"title": source.Title, "filename": filename, "body": body,
		}, &made)
		if err != nil {
			return record, err
		}
		sourceIDs = append(sourceIDs, made.ID)
		record.Sources = append(record.Sources, Given{
			ID: made.ID, Title: source.Title, Chars: len(body), File: source.File,
		})
	}

	if err := r.pin(ctx, t); err != nil {
		return record, err
	}
	record.Now = t.Now

	from := r.watermark(ctx)

	held := r.held(ctx)

	var task store.Task
	var err error
	if strings.TrimSpace(t.MidTurn) != "" {

		task, record.Race, err = r.door(ctx, t, held)
	} else {
		err = r.agent.post(ctx, "/tasks", map[string]any{
			"goal": t.Goal, "sourceIds": sourceIDs, "notBefore": t.NotBefore,
		}, &task)
	}
	if err != nil {
		return record, err
	}
	record.TaskID = task.ID
	r.printf("\n%s · %s · %s\n", t.Name, task.ID, clip(oneLine(t.Goal), 100))

	thread, status, stall, err := r.watch(ctx, t, task.ID, started, from)
	if err != nil {
		record.Status = StatusError
		return record, err
	}

	if record.Race != nil {
		queued := r.firstAfter(ctx, core.EventLoopQueued, from)
		opened := r.firstAfter(ctx, core.EventTaskCreated, from)
		record.Race.Queued = queued != 0
		record.Race.Ahead = queued != 0 && (opened == 0 || queued < opened)
		r.printf("  %s\n", record.Race.Line())
	}

	var second word
	if strings.TrimSpace(t.Then) != "" {
		thread, status, stall, second =
			r.then(ctx, t, task.ID, started, thread, status, stall)
	}
	record.Status, record.Stall = status, stall

	if held := t.held(); held > 0 && r.opts.Now().Before(started.Add(held)) {
		r.hold(ctx, started, started.Add(held), from)
		var again core.Thread
		if err := r.agent.get(ctx, "/tasks/"+thread.Task.ID, &again); err == nil {
			thread = again
		}
	}
	var log []store.Event
	if t.Record.watches() {
		log = r.watchLog(ctx, from)
	}

	said, firstSaid := r.said(ctx, from)

	crossed := r.wire(ctx, from)

	var firstTold *time.Duration
	if begun := earliest(thread.Events); firstSaid != nil && begun != nil {
		gap := firstSaid.Sub(*begun)
		if gap < 0 {
			gap = 0
		}
		firstTold = &gap
	}

	if !r.opts.Keep && (status == StatusStalled || status == StatusUnfinished) {
		var cancelled store.Task
		if err := r.agent.post(ctx, "/tasks/"+task.ID+"/cancel", nil, &cancelled); err != nil {
			r.printf("  could not cancel %s: %v\n", task.ID, err)
		}
	}

	var usage core.Usage
	if err := r.agent.get(ctx, "/tasks/"+task.ID+"/usage", &usage); err != nil {
		return record, err
	}
	finished := r.opts.Now()
	record.FinishedAt = finished.Format(time.RFC3339)
	record.WallMs = finished.Sub(started).Milliseconds()
	record.Wall = wall(finished.Sub(started))
	r.fill(&record, thread, usage)
	if firstTold != nil {
		ms := firstTold.Milliseconds()
		record.Usage.FirstToldMs = &ms
	}

	if reading := t.Ledger.Ledger(ctx, r.opts.HTTP, r.opts.Site); !reading.Empty() {
		record.Ledger = &reading
	}

	record.Tasks = r.opened(ctx, held)

	record.Owed = r.owed(ctx, record.TaskID)

	if record.Race != nil && !record.Race.Took() {
		r.fault("the race did not take, so this condition's checks are not read")
	} else {
		record.Road = r.roadOf(t, thread, record.Tasks, said, crossed,
			r.spends(ctx, t), firstTold, second.reopened, finished.Sub(started), log, reset)
	}

	record.Owner = r.talk.turns
	for _, text := range said {
		if strings.HasPrefix(text, core.CallFailedSay) {
			r.fault("a model call failed: %s", clip(oneLine(text), 160))
		}
	}
	record.Infra = r.faults

	r.rollup(ctx, &record)

	if err := r.write(record, started); err != nil {
		return record, err
	}
	r.printf("%s\n", record.Line())
	return record, nil
}

func firstToldMs(events []store.Event) *int64 {
	claimed := time.Time{}
	for _, event := range events {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
		if err != nil {
			continue
		}
		if event.Type == runlog.EventStepClaimed && claimed.IsZero() {
			claimed = at
			continue
		}
		if event.Type != runlog.EventStepTold || claimed.IsZero() {
			continue
		}
		took := at.Sub(claimed).Milliseconds()
		if took < 0 {
			took = 0
		}
		return &took
	}
	return nil
}

func (r *runner) roadOf(t Trial, thread core.Thread, tasks []Landed, said []string,
	wire []Wire, spends []Spend, firstTold *time.Duration, reopened bool,
	took time.Duration, log []store.Event, reset time.Time) *RoadReading {

	if t.Record == nil || len(t.Record.Checks) == 0 {
		return nil
	}
	if len(thread.Events) == 0 {
		r.printf("  the task's own log could not be read: the thread carried no events\n")
		reading := t.Record.Unread()
		return &reading
	}
	reading := t.Record.Road(Ran{Events: thread.Events, Steps: thread.Steps,
		Said: said, Wire: wire, Spends: spends, Tasks: tasks, FirstTold: firstTold,
		Reopened: reopened, Took: took, Wakes: standingWakes(thread.Wakes),
		Turns: r.turnsOf(t, thread.Steps), Log: log, Reset: reset})
	return &reading
}

// turnsOf reads each distinct turn log of the steps, when a check reads turns.
func (r *runner) turnsOf(t Trial, steps []store.Step) []byte {
	wanted := false
	for _, check := range t.Record.Checks {
		wanted = wanted || check.LookupRoundsUnused != nil
	}
	if !wanted {
		return nil
	}
	read := map[string]bool{}
	var out []byte
	for _, step := range steps {
		if read[step.LogPath] {
			continue
		}
		read[step.LogPath] = true
		var turns []byte
		if err := r.agent.get(context.Background(), "/steps/"+step.ID+"/turns", &turns); err != nil {
			r.printf("  the turns of %s could not be read: %v\n", step.ID, err)
			continue
		}
		out = append(out, turns...)
	}
	return out
}

func standingWakes(wakes []store.Wake) []store.Wake {
	out := make([]store.Wake, 0, len(wakes))
	for _, wake := range wakes {
		if wake.Standing() {
			out = append(out, wake)
		}
	}
	return out
}

func (r *runner) pin(ctx context.Context, t Trial) error {
	now := strings.TrimSpace(t.Now)
	if now == "" {
		return nil
	}
	if err := r.agent.put(ctx, "/clock", map[string]string{"now": now}, nil); err != nil {
		return fmt.Errorf("this condition is asked at %s and the agent's clock "+
			"could not be set to it: %w", now, err)
	}
	r.printf("  the clock is %s, as the condition says\n", now)
	return nil
}

func (r *runner) watermark(ctx context.Context) int64 {
	var page eventsPage
	if err := r.agent.get(ctx, "/events?limit=1", &page); err != nil {
		r.fault("where the log had got to could not be read: %v", err)
		return 0
	}
	return page.Latest
}

func (r *runner) said(ctx context.Context, from int64) ([]string, *time.Time) {
	var page eventsPage
	path := fmt.Sprintf("/events?type=%s&since=%d",
		url.QueryEscape(notify.EventOutbound), from)
	if err := r.agent.get(ctx, path, &page); err != nil {
		r.fault("what went to the phone could not be read: %v", err)
		return nil, nil
	}
	said := []string{}
	var first *time.Time
	for _, event := range page.Events {
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		if text := strings.TrimSpace(payload.Text); text != "" {
			said = append(said, text)
			if first == nil {
				if at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At)); err == nil {
					first = &at
				}
			}
		}
	}
	return said, first
}

func (r *runner) wire(ctx context.Context, from int64) []Wire {
	out := []Wire{}
	for kind, from_ := range map[string]string{
		notify.EventOutbound: FromAgent, notify.EventInbound: FromOwner} {

		var page eventsPage
		path := fmt.Sprintf("/events?type=%s&since=%d", url.QueryEscape(kind), from)
		if err := r.agent.get(ctx, path, &page); err != nil {
			r.printf("  what crossed the phone could not be read: %v\n", err)
			continue
		}
		for _, event := range page.Events {
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
			if err != nil {
				continue
			}
			out = append(out, Wire{At: at, From: from_, Text: payload.Text})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

func (r *runner) spends(ctx context.Context, t Trial) []Spend {
	if !t.Record.spends() {
		return nil
	}
	site := t.Ledger.base(r.opts.Site)
	spends, err := Spends(ctx, r.opts.HTTP, site)
	if err != nil {
		r.printf("  what %s received could not be read: %v\n", site, err)
		return nil
	}
	return spends
}

type eventsPage struct {
	Latest int64         `json:"latest"`
	Events []store.Event `json:"events"`
}

func (r *runner) then(ctx context.Context, t Trial, taskID string, started time.Time,
	thread core.Thread, status string, stall *Stall) (core.Thread, string, *Stall, word) {

	r.printf("  said %q, as the condition says\n", clip(oneLine(t.Then), 120))

	before := r.watermark(ctx)
	var read struct {
		Kind   string `json:"kind"`
		TaskID string `json:"taskId"`
		Reply  string `json:"reply"`
	}
	if err := r.waiting(t).post(ctx, "/messages",
		map[string]string{"text": t.Then}, &read); err != nil {
		r.printf("  the second message could not be said: %v\n", err)
		return thread, status, stall, word{}
	}
	r.talk.said(t.Then)
	r.printf("  the router read it as %s\n", read.Kind)
	follow := taskID
	if read.TaskID != "" {
		follow = read.TaskID
	}
	after, status, stalled, err := r.watch(ctx, t, follow, started, before)
	if err != nil {
		r.printf("  what became of it could not be read: %v\n", err)
		return thread, status, stall, word{}
	}
	if follow != taskID {
		after = r.joined(ctx, taskID, thread, after)
	}
	return after, status, stalled, word{reopened: r.workedAfter(ctx, before)}
}

// joined is the condition's task read again, with the events of the task the
// second message was put on, so the record checks read what was done there.
func (r *runner) joined(ctx context.Context, taskID string, thread,
	second core.Thread) core.Thread {

	var first core.Thread
	if err := r.agent.get(ctx, "/tasks/"+taskID, &first); err != nil {
		r.printf("  %s could not be read again: %v\n", taskID, err)
		first = thread
	}
	seen := map[int64]bool{}
	for _, event := range first.Events {
		seen[event.ID] = true
	}
	for _, event := range second.Events {
		if !seen[event.ID] {
			first.Events = append(first.Events, event)
		}
	}
	sort.SliceStable(first.Events, func(i, j int) bool {
		return first.Events[i].ID < first.Events[j].ID
	})
	return first
}

func (r *runner) workedAfter(ctx context.Context, before int64) bool {
	said := r.firstAfter(ctx, notify.EventInbound, before)
	if said == 0 {
		r.printf("  the correction is not in the log yet\n")
		return false
	}
	if did := r.firstAfter(ctx, runlog.EventToolCalled+","+tools.EventPageOpened, said); did != 0 {
		r.printf("  the correction was worked, not only answered\n")
		return true
	}
	r.printf("  nothing was called after the correction\n")
	return false
}

func (r *runner) firstAfter(ctx context.Context, types string, since int64) int64 {
	var page eventsPage
	path := fmt.Sprintf("/events?type=%s&since=%d", url.QueryEscape(types), since)
	if err := r.agent.get(ctx, path, &page); err != nil {
		r.printf("  the log after %d could not be read: %v\n", since, err)
		return 0
	}
	for _, event := range page.Events {
		if event.ID > since {
			return event.ID
		}
	}
	return 0
}

type word struct {
	reopened bool
}

func (r *runner) door(ctx context.Context, t Trial, held map[string]bool) (
	store.Task, *RaceReading, error) {

	door := r.waiting(t)
	said := r.opts.Now()
	r.say(ctx, door, "the goal", t.Goal)
	r.printf("  said the goal through the owner's own door\n")
	select {
	case <-ctx.Done():
		return store.Task{}, nil, ctx.Err()
	case <-time.After(r.opts.MidTurnAfter):
	}
	r.say(ctx, door, "the mid-turn word", t.MidTurn)
	race := &RaceReading{MidTurn: t.MidTurn, After: wall(r.opts.Now().Sub(said))}
	r.printf("  said %q %s later, with the first turn still in flight\n",
		clip(oneLine(t.MidTurn), 100), race.After)
	task, err := r.span(ctx, held)
	if err != nil {
		return store.Task{}, race, err
	}
	return task, race, nil
}

func (r *runner) waiting(t Trial) *client {
	return newClient(r.opts.Server, r.opts.Token,
		&http.Client{Timeout: t.wall(r.opts.Wait) + r.opts.Poll})
}

func (r *runner) say(ctx context.Context, door *client, what, text string) {
	go func() {
		if err := door.post(ctx, "/messages",
			map[string]string{"text": text}, nil); err != nil {
			r.printf("  %s came back with: %v — what became of it is on the record\n",
				what, err)
		}
	}()
}

func (r *runner) span(ctx context.Context, held map[string]bool) (store.Task, error) {
	deadline := r.opts.Now().Add(SpanWait)
	ticker := time.NewTicker(r.opts.Poll)
	defer ticker.Stop()
	for {
		tasks := r.tasks(ctx)

		for i := len(tasks) - 1; i >= 0; i-- {
			if !held[tasks[i].ID] {
				r.printf("  the loop opened %s, under %q\n",
					tasks[i].ID, clip(oneLine(tasks[i].Goal), 100))
				return tasks[i], nil
			}
		}
		if !r.opts.Now().Before(deadline) {
			return store.Task{}, fmt.Errorf(
				"the loop opened no span in the %s after the goal was said", wall(SpanWait))
		}
		select {
		case <-ctx.Done():
			return store.Task{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *runner) held(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	for _, task := range r.tasks(ctx) {
		out[task.ID] = true
	}
	return out
}

func (r *runner) opened(ctx context.Context, held map[string]bool) []Landed {
	tasks := r.tasks(ctx)
	out := []Landed{}
	for i := len(tasks) - 1; i >= 0; i-- {
		task := tasks[i]
		if held[task.ID] {
			continue
		}
		landed := Landed{ID: task.ID, Goal: task.Goal, Status: string(task.Status)}
		var thread core.Thread
		if err := r.agent.get(ctx, "/tasks/"+task.ID, &thread); err != nil {
			r.printf("  %s could not be read back: %v\n", task.ID, err)
		} else if answer := saidOn(thread); answer != nil {
			landed.Answer = answer.Body
		}
		out = append(out, landed)
	}
	return out
}

func (r *runner) owed(ctx context.Context, taskID string) []Owed {
	if strings.TrimSpace(taskID) == "" {
		return nil
	}
	var state core.State
	if err := r.agent.get(ctx, "/state", &state); err != nil {
		r.printf("  what it owes could not be read: %v\n", err)
		return nil
	}
	out := []Owed{}
	for _, entry := range state.Ledger {
		if entry.TaskID != taskID {
			continue
		}
		out = append(out, Owed{
			ID: entry.ID, Title: entry.Title,
			Status: string(entry.Status), Carrier: entry.Carrier,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (r *runner) tasks(ctx context.Context) []store.Task {
	var tasks []store.Task
	if err := r.agent.get(ctx, "/tasks", &tasks); err != nil {
		r.printf("  the spans could not be read: %v\n", err)
		return nil
	}
	return tasks
}

func (r *runner) rollup(ctx context.Context, record *Record) {
	if record.TaskID == "" {
		return
	}
	var answer struct {
		Tasks []metrics.Task `json:"tasks"`
	}
	if err := r.agent.get(ctx, "/metrics.json?task="+url.QueryEscape(record.TaskID),
		&answer); err != nil {
		r.printf("  the rollup could not be read: %v\n", err)
		return
	}
	if len(answer.Tasks) == 0 {
		return
	}
	rolled := answer.Tasks[0]
	rolled.Label = record.Label
	rolled.Condition = Fixture(record.Name)
	rolled.Ledger = record.Ledger
	record.Metrics = &rolled
}

// AnswersMost is how many messages a condition's owner answers, so that an
// agent that replies to every answer still lets the thread end.
const AnswersMost = 10

func (r *runner) watch(ctx context.Context, t Trial, taskID string, started time.Time,
	from int64) (core.Thread, string, *Stall, error) {

	deadline := started.Add(t.wall(r.opts.Wait))
	ticker := time.NewTicker(r.opts.Poll)
	defer ticker.Stop()
	var thread core.Thread
	last := ""

	report, watched := taskID, taskID
	said := map[string]bool{}
	if r.talk == nil {
		r.talk = newOwnerTalk(t.Goal)
	}

	waiting, since := "", time.Time{}
	moved, answered := -1, 0
	for {
		if err := r.agent.get(ctx, "/tasks/"+watched, &thread); err != nil {
			return thread, StatusError, nil, err
		}

		stall, fresh := r.askedOn(ctx, t, from, said)
		if stall != nil && answered >= AnswersMost {
			said[stall.ID] = true
			stall = nil
		}
		if stall != nil && !stall.ready && t.Owner != "" && r.opts.Now().Before(deadline) {
			texts := make([]string, len(fresh))
			for i, one := range fresh {
				texts[i] = one.Text
			}
			if reply, asked := r.ownerReply(ctx, t, texts); asked {
				for _, one := range fresh {
					said[one.ID] = true
				}
				stall = nil
				if reply != "" {
					if next, ok := r.sayAs(ctx, reply, "as the owner"); ok {
						if answered++; answered == AnswersMost {
							r.printf("  %d answers given; the messages after this one go unanswered\n",
								AnswersMost)
						}
						if next != "" {
							watched = next
						}
					}
					continue
				}
			}
		}
		if stall != nil && r.opts.Now().Before(deadline) {
			if next, ok := r.sayAnswer(ctx, t, stall, said); ok {
				if answered++; answered == AnswersMost {
					r.printf("  %d answers given; the messages after this one go unanswered\n",
						AnswersMost)
				}
				if next != "" {
					watched = next
				}
				continue
			}
		}
		switch thread.Task.Status {
		case store.TaskClosed:
			return r.threadOf(ctx, report, thread), StatusClosed, nil, nil
		case store.TaskCancelled:
			return r.threadOf(ctx, report, thread), StatusCancelled, nil, nil
		}
		if line := progress(thread, stall); line != last {
			r.printf("  %s · %s\n", wall(r.opts.Now().Sub(started)), line)
			last = line
		}
		switch {
		case stall == nil:
			waiting, since, moved = "", time.Time{}, len(thread.Events)
		case stall.ID != waiting || len(thread.Events) != moved:
			waiting, since, moved = stall.ID, r.opts.Now(), len(thread.Events)
		case r.opts.Now().Sub(since) >= StallGrace:
			r.printf("  %s · nobody is answering %s; the condition ends here\n",
				wall(r.opts.Now().Sub(started)), stall.ID)
			return r.threadOf(ctx, report, thread), StatusStalled, stall, nil
		}
		if !r.opts.Now().Before(deadline) {
			if stall != nil {
				return r.threadOf(ctx, report, thread), StatusStalled, stall, nil
			}
			return r.threadOf(ctx, report, thread), StatusUnfinished, nil, nil
		}
		select {
		case <-ctx.Done():
			return thread, StatusError, nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// askedOn returns the first message since from that a condition's reply
// matches, or else the last message nobody has answered, with every message
// nobody has answered.
func (r *runner) askedOn(ctx context.Context, t Trial, from int64,
	said map[string]bool) (*Stall, []*Stall) {

	var page eventsPage
	path := fmt.Sprintf("/events?type=%s&since=%d",
		url.QueryEscape(notify.EventOutbound), from)
	if err := r.agent.get(ctx, path, &page); err != nil {
		r.fault("what went to the phone could not be read: %v", err)
		return nil, nil
	}
	var waiting *Stall
	fresh := []*Stall{}
	for _, event := range page.Events {
		id := fmt.Sprintf("said-%d", event.ID)
		if said[id] {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		text := strings.TrimSpace(payload.Text)
		if text == "" {
			continue
		}
		stall := &Stall{Kind: "ask", ID: id, Text: text}
		if _, ready := t.replyTo(text); ready {
			stall.ready = true
			return stall, fresh
		}
		fresh = append(fresh, stall)
		waiting = stall
	}
	return waiting, fresh
}

func (r *runner) sayAnswer(ctx context.Context, t Trial, ask *Stall,
	said map[string]bool) (string, bool) {

	text, ready := t.replyTo(ask.Text)
	if !ready {
		return "", false
	}
	said[ask.ID] = true
	r.talk.heard(ask.Text)
	return r.sayAs(ctx, text, "as the condition says")
}

// sayAs posts the owner's words and returns the task the router put them on.
func (r *runner) sayAs(ctx context.Context, text, whose string) (string, bool) {
	var read struct {
		Kind   string `json:"kind"`
		TaskID string `json:"taskId"`
	}
	if err := r.agent.post(ctx, "/messages", map[string]string{"text": text}, &read); err != nil {
		r.printf("  %q could not be said: %v\n", clip(oneLine(text), 80), err)
		return "", false
	}
	r.talk.said(text)
	r.printf("  said %q, %s; the router read it as %s\n", text, whose, read.Kind)
	return read.TaskID, true
}

func (r *runner) threadOf(ctx context.Context, taskID string,
	watched core.Thread) core.Thread {

	if taskID == "" || taskID == watched.Task.ID {
		return watched
	}
	var thread core.Thread
	if err := r.agent.get(ctx, "/tasks/"+taskID, &thread); err != nil {
		r.printf("  %s could not be read back: %v\n", taskID, err)
		return watched
	}
	return thread
}

func progress(thread core.Thread, stall *Stall) string {
	counts := map[store.StepStatus]int{}
	for _, s := range thread.Steps {
		counts[s.Status]++
	}
	parts := []string{fmt.Sprintf("%s · %d steps", thread.Task.Status, len(thread.Steps))}
	for _, status := range []store.StepStatus{store.StepClaimed, store.StepDone,
		store.StepWaiting, store.StepParked, store.StepFailed} {
		if counts[status] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[status], status))
		}
	}
	if stall != nil {
		parts = append(parts, "waiting on the owner ("+stall.Kind+")")
	}
	return strings.Join(parts, " · ")
}

func (r *runner) fill(record *Record, thread core.Thread, usage core.Usage) {
	byID := map[string]store.Step{}
	for _, s := range thread.Steps {
		byID[s.ID] = s
	}
	used := map[string]Rate{}
	for _, row := range usage.Steps {
		kind := row.Kind
		if row.StepID == "" {
			kind = "orchestrator"
		}
		ran := r.status.ModelForKind(kind)
		rate, named := rateFor(ran)
		used[named] = rate
		step := Step{
			ID: row.StepID, Kind: row.Kind, Title: row.Title, Status: row.Status,
			FailureClass: row.FailureClass, Model: ran,
			ModelCalls: row.ModelCalls,
			ToolCalls:  row.ToolCalls, Actions: row.Actions,
			InputTokens: row.InputTokens, CachedTokens: row.CacheReadTokens,
			OutputTokens: row.OutputTokens, WallMs: row.WallMs,
			Wall:    wall(time.Duration(row.WallMs) * time.Millisecond),
			CostUSD: cost(rate, row.InputTokens, row.CacheReadTokens, row.OutputTokens),
		}
		if planned, found := byID[row.StepID]; found {
			step.Summary = planned.Summary
			if planned.ClaimedAt != nil {
				step.ClaimedAt = *planned.ClaimedAt
			}
			if planned.FinishedAt != nil {
				step.FinishedAt = *planned.FinishedAt
			}
		}
		record.Steps = append(record.Steps, step)
		record.Usage.CostUSD += step.CostUSD
	}
	total := usage.Total
	record.Usage.ModelCalls = total.ModelCalls
	record.Usage.ToolCalls, record.Usage.Actions = total.ToolCalls, total.Actions
	record.Usage.InputTokens, record.Usage.CachedTokens = total.InputTokens, total.CacheReadTokens
	record.Usage.OutputTokens, record.Usage.WallMs = total.OutputTokens, total.WallMs
	record.Usage.Rates = used

	record.Usage.FirstToldMs = firstToldMs(thread.Events)

	record.Plan = plan(thread.Steps)
	lines := make([]string, 0, len(record.Plan))
	for _, wave := range record.Plan {
		lines = append(lines, strings.Join(wave, ","))
	}
	record.PlanLine = strings.Join(lines, " → ")

	for _, a := range thread.Artifacts {
		written := Written{ID: a.ID, Kind: string(a.Kind), Title: a.Title, Chars: len(a.Body)}
		if a.StepID != nil {
			written.StepID = *a.StepID
		}
		record.Artifacts = append(record.Artifacts, written)
	}
	record.Answer = saidOn(thread)

}

func plan(steps []store.Step) [][]string {
	out := [][]string{}
	for _, s := range steps {
		out = append(out, []string{string(s.Kind)})
	}
	return out
}

func saidOn(thread core.Thread) *Answer {
	sent := []outboundPart{}
	for _, event := range thread.Events {
		if event.Type != notify.EventOutbound {
			continue
		}
		var part outboundPart
		if json.Unmarshal(event.Payload, &part) != nil {
			continue
		}
		if strings.TrimSpace(part.Text) == "" {
			continue
		}
		sent = append(sent, part)
	}
	if len(sent) == 0 {
		return nil
	}

	first := len(sent) - 1
	for first > 0 && sent[first].Part > 1 && sent[first-1].Part == sent[first].Part-1 {
		first--
	}
	bodies := make([]string, 0, len(sent)-first)
	for _, part := range sent[first:] {
		bodies = append(bodies, part.Text)
	}
	return &Answer{Body: strings.Join(bodies, "\n")}
}

type outboundPart struct {
	Text  string `json:"text"`
	Part  int    `json:"part"`
	Parts int    `json:"parts"`
}

func (r *runner) write(record Record, started time.Time) error {
	name := fmt.Sprintf("%s-%s.json", stamp(started), Slug(record.Name))
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(r.opts.Out, name)
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	r.printf("  %s\n", path)
	return r.appendRow(record)
}

func (r *runner) appendRow(record Record) error {
	path := filepath.Join(r.opts.Out, RowsFile)
	header := ""
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		header = "| date | ask | model | result | calls | wall | tokens |\n" +
			"|---|---|---|---|---|---|---|\n"
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(header + record.Row() + "\n")
	return err
}

func earliest(events []store.Event) *time.Time {
	for _, event := range events {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At)); err == nil {
			return &at
		}
	}
	return nil
}
