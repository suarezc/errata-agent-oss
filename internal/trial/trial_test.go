package trial

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/metrics"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

type agent struct {
	server *httptest.Server

	mu        sync.Mutex
	reads     int
	sources   []map[string]any
	created   map[string]any
	cancelled int
	closeOn   int
	thread    core.Thread
	usage     core.Usage

	stall bool

	answered bool

	posted []map[string]any

	rollupFor string

	reply string

	says []string
	log  []store.Event

	owed []store.Entry
}

func (a *agent) append(eventType string, payload map[string]any) int64 {
	body, _ := json.Marshal(payload)
	event := store.Event{ID: int64(len(a.log) + 1), Type: eventType, Payload: body}
	a.log = append(a.log, event)
	return event.ID
}

func (a *agent) said(text string) {
	a.append(notify.EventOutbound, map[string]any{
		"kind": "reply", "text": text, "part": 1, "parts": 1,
	})
}

func (a *agent) outbound() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, event := range a.log {
		if event.Type != notify.EventOutbound {
			continue
		}
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(event.Payload, &payload)
		out = append(out, payload.Text)
	}
	return out
}

func newAgent(t *testing.T) *agent {
	t.Helper()
	a := &agent{closeOn: 3, created: map[string]any{}}
	a.thread, a.usage = threadAndUsage()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {

		write(w, map[string]any{
			"provider": "codex-oauth", "label": "codex-oauth", "signedIn": true,
			"tools": true,
			"settings": map[string]any{
				"model": "gpt-5.6-terra", "effort": "high",
				"writerEffort": "medium", "tier": "priority",
			},
		})
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.posted = append(a.posted, body)
		reply := a.reply

		if strings.TrimSpace(reply) != "" {
			a.said(reply)
		}

		a.answered = a.answered || a.stall
		a.mu.Unlock()
		write(w, map[string]any{
			"kind": "reply", "kinds": []string{"reply"}, "taskId": "t1", "reply": reply,
		})
	})

	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		since, _ := strconv.ParseInt(query.Get("since"), 10, 64)
		limit, err := strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 {
			limit = 500
		}
		wanted := map[string]bool{}
		for _, name := range strings.Split(query.Get("type"), ",") {
			if name != "" {
				wanted[name] = true
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		events := []store.Event{}
		for _, event := range a.log {
			if event.ID <= since || len(events) >= limit {
				continue
			}
			if len(wanted) > 0 && !wanted[event.Type] {
				continue
			}
			events = append(events, event)
		}
		write(w, map[string]any{"latest": int64(len(a.log)), "events": events})
	})
	mux.HandleFunc("POST /sources", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.sources = append(a.sources, body)
		id := "src" + itoa(len(a.sources))
		a.mu.Unlock()
		write(w, store.Artifact{ID: id, Kind: store.KindSource,
			Title: str(body["title"]), Body: str(body["body"])})
	})
	mux.HandleFunc("POST /tasks", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.created = body
		a.mu.Unlock()
		write(w, store.Task{ID: "t1", Goal: str(body["goal"]), Status: store.TaskOpen})
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if a.reads == 0 {

			for _, text := range a.says {
				a.said(text)
			}

			if a.stall {
				a.said("Which showing do you want — 7:20 PM or 9:40 PM?")
			}
		}
		a.reads++
		thread := a.thread
		if a.stall {

			thread.Task.Status = store.TaskOpen
			if a.answered {
				thread.Task.Status = store.TaskClosed
			}
		} else if a.reads >= a.closeOn {
			thread.Task.Status = store.TaskClosed
		} else {
			thread.Task.Status = store.TaskOpen
		}
		a.mu.Unlock()
		write(w, thread)
	})

	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		write(w, core.State{Ledger: a.owed})
	})
	mux.HandleFunc("GET /tasks/{id}/usage", func(w http.ResponseWriter, r *http.Request) {
		write(w, a.usage)
	})

	mux.HandleFunc("GET /metrics.json", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.rollupFor = r.URL.Query().Get("task")
		a.mu.Unlock()
		write(w, map[string]any{"tasks": []metrics.Task{{
			ID: "t1", Goal: "What's a fun activity I can do near me tonight?",
			Status: "closed", Calls: 22, Actions: 9, KeyPresses: 7,
			FoundBy: map[string]int{"id": 5, "ref/held": 2},
		}}})
	})
	mux.HandleFunc("POST /tasks/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.cancelled++
		a.mu.Unlock()
		task := a.thread.Task
		task.Status = store.TaskCancelled
		write(w, task)
	})
	a.server = httptest.NewServer(mux)
	t.Cleanup(a.server.Close)
	return a
}

func write(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func str(value any) string {
	text, _ := value.(string)
	return text
}

func threadAndUsage() (core.Thread, core.Usage) {
	step := func(id, kind, title string) store.Step {
		claimed, finished := "2026-09-03T10:00:05Z", "2026-09-03T10:01:00Z"
		return store.Step{ID: id, TaskID: "t1", Kind: store.StepKind(kind),
			Title: title, Status: store.StepDone, Summary: title + " landed",
			ClaimedAt: &claimed, FinishedAt: &finished}
	}
	s3 := "s3"
	thread := core.Thread{
		Task: store.Task{ID: "t1", Goal: "What's a fun activity I can do near me tonight?",
			Status: store.TaskOpen, CreatedAt: "2026-09-03T10:00:00Z"},
		Steps: []store.Step{
			step("s1", "worker", "Read what is on near here"),
			step("s2", "browser", "Check the venue pages"),
			step("s3", "worker", "Write the answer"),
		},
		Artifacts: []store.Artifact{
			{ID: "a1", Kind: store.KindEvidence, Title: "Listings", Body: "…"},
			{ID: "a2", StepID: &s3, Kind: store.KindReport, Title: "Tonight near you",
				Body: "Three things are on tonight within a short drive."},
		},

		Events: []store.Event{{ID: 1, Type: notify.EventOutbound,
			At: "2026-09-03T10:01:00Z", Payload: json.RawMessage(
				`{"kind":"message","taskId":"t1","part":1,"parts":1,` +
					`"text":"Three things are on tonight within a short drive."}`)}},
	}
	usage := core.Usage{Steps: []core.StepUsage{
		{Title: "Planning and re-planning", Kind: "orchestrator", Usage: store.Usage{
			ModelCalls:  3,
			InputTokens: 20000, CacheReadTokens: 5000, OutputTokens: 1000, WallMs: 20000}},
		{StepID: "s1", Kind: "worker", Title: "Read what is on near here", Status: "done",
			Usage: store.Usage{
				ModelCalls: 4, InputTokens: 30000, CacheReadTokens: 10000, OutputTokens: 2000}},
		{StepID: "s2", Kind: "browser", Title: "Check the venue pages", Status: "done",
			Usage: store.Usage{
				ModelCalls: 12, Actions: 9,
				InputTokens: 400000, CacheReadTokens: 250000, OutputTokens: 4000}},
		{StepID: "s3", Kind: "worker", Title: "Write the answer", Status: "done",
			Usage: store.Usage{
				ModelCalls: 3, InputTokens: 20000, OutputTokens: 3000}},
	}}
	usage.Total = core.StepUsage{Title: "Total", Usage: store.Usage{
		ModelCalls: 22, Actions: 9,
		InputTokens: 470000, CacheReadTokens: 265000, OutputTokens: 10000, WallMs: 200000}}
	return thread, usage
}

type clock struct {
	at   time.Time
	step time.Duration
}

func (c *clock) now() time.Time {
	at := c.at
	c.at = c.at.Add(c.step)
	return at
}

func TestTheRecordSaysWhichModelAnswered(t *testing.T) {
	fake := newAgent(t)
	said := &strings.Builder{}
	at := &clock{at: time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: t.TempDir(),
		Root: t.TempDir(), Poll: time.Millisecond, Stdout: said, Now: at.now,
	}, []Trial{{Name: "tonight", Goal: "What's on near me tonight?"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	settings := records[0].Server.Settings
	if settings.Model != "gpt-5.6-terra" || settings.Effort != "high" ||
		settings.Tier != "priority" {
		t.Errorf("settings = %+v", settings)
	}
	if banner := said.String(); !strings.Contains(banner,
		"model gpt-5.6-terra · effort high · writer effort medium · tier priority") {
		t.Errorf("banner = %q", banner)
	}

	for _, step := range records[0].Steps {
		if step.Model != "gpt-5.6-terra" {
			t.Errorf("step %q (%s) ran on %q", step.ID, step.Kind, step.Model)
		}
	}
}

func TestATrialThatClosesIsWrittenDownWhole(t *testing.T) {
	fake := newAgent(t)
	dir := t.TempDir()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "report.md"), []byte("# Q2\n\nRevenue $1.42M.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := &clock{at: time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: dir, Root: root,
		Label: "after the plan-prompt change", Poll: time.Millisecond,
		Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{
		Name: "tonight", Goal: "What's a fun activity I can do near me tonight?",
		Sources: []Source{{Title: "Fernwood Supply Co. — Q2 2026", File: "report.md"}},
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}

	if len(fake.sources) != 1 || !strings.Contains(str(fake.sources[0]["body"]), "Revenue $1.42M") {
		t.Fatalf("sources = %+v", fake.sources)
	}
	if str(fake.sources[0]["filename"]) != "report.md" {
		t.Errorf("filename = %q", fake.sources[0]["filename"])
	}
	ids, _ := fake.created["sourceIds"].([]any)
	if len(ids) != 1 || ids[0] != "src1" {
		t.Errorf("the task was created with sourceIds %v", fake.created["sourceIds"])
	}

	path := filepath.Join(dir, "20260903-100000-tonight.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no record at %s: %v", path, err)
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.Status != StatusClosed || record.TaskID != "t1" {
		t.Errorf("status = %q, task = %q", record.Status, record.TaskID)
	}
	if record.Label != "after the plan-prompt change" {
		t.Errorf("label = %q", record.Label)
	}
	if record.Server.Provider != "codex-oauth" ||
		record.Server.Settings.Model != "gpt-5.6-terra" {
		t.Errorf("server = %+v", record.Server)
	}
	if record.PlanLine != "worker → browser → worker" {
		t.Errorf("plan = %q", record.PlanLine)
	}
	if record.Answer == nil || !strings.HasPrefix(record.Answer.Body, "Three things are on tonight") {
		t.Errorf("answer = %+v", record.Answer)
	}
	if len(record.Steps) != 4 || record.Steps[0].Kind != "orchestrator" {
		t.Fatalf("steps = %+v", record.Steps)
	}

	if record.Steps[0].Model != "gpt-5.6-terra" || record.Steps[1].Model != "gpt-5.6-terra" {
		t.Errorf("models = %q, %q", record.Steps[0].Model, record.Steps[1].Model)
	}
	if got := round(record.Steps[0].CostUSD); got != 0.043 {
		t.Errorf("the task's own row cost %v, want 0.043", got)
	}
	if record.Steps[2].Summary != "Check the venue pages landed" {
		t.Errorf("the browser step did not pick up the thread's own fields: %+v", record.Steps[2])
	}
	if record.Usage.ModelCalls != 22 || record.Usage.Actions != 9 {
		t.Errorf("usage = %+v", record.Usage)
	}
	if got := round(record.Usage.CostUSD); got != 0.583 {
		t.Errorf("cost = %v, want 0.583", got)
	}
	if record.Usage.Rates["gpt-5.6-terra"].Out != 12 {
		t.Errorf("the rates the estimate used are not on the record: %+v", record.Usage.Rates)
	}
	if len(record.Artifacts) != 2 || record.Artifacts[1].Kind != "report" {
		t.Errorf("artifacts = %+v", record.Artifacts)
	}
	if fake.cancelled != 0 {
		t.Errorf("a closed task was cancelled %d times", fake.cancelled)
	}

	rows, err := os.ReadFile(filepath.Join(dir, RowsFile))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rows)), "\n")
	if len(lines) != 3 {
		t.Fatalf("rows.md = %q", rows)
	}
	if lines[0] != "| date | ask | model | result | calls | wall | tokens |" {
		t.Errorf("header = %q", lines[0])
	}
	want := "| 2026-09-03 | \"What's a fun activity I can do near me tonight?\" " +
		"(tonight, t1) — after the plan-prompt change | codex-oauth · terra at high · browser " +
		"| closed: 3 steps (worker → browser → worker) — Three things are on tonight " +
		"within a short drive. | 22 model, 9 actions | 0s " +
		"| 205k uncached / 265k cached / 10k out — ~$0.58 at API rates |"
	if lines[2] != want {
		t.Errorf("row =\n%s\nwant\n%s", lines[2], want)
	}
	if lines[2] != record.Row() {
		t.Errorf("the row on disk is not the record's own row")
	}
}

func TestATaskWaitingOnTheOwnerIsStalledAndCancelled(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true
	dir := t.TempDir()
	at := &clock{at: time.Date(2026, 9, 3, 11, 0, 0, 0, time.UTC), step: time.Minute}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: dir, Poll: time.Millisecond,
		Wait: 3 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "hooky", Goal: "Two tickets to Coyote v Acme."}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	record := records[0]
	if record.Status != StatusStalled {
		t.Fatalf("status = %q", record.Status)
	}
	if record.Stall == nil || record.Stall.Kind != "ask" {
		t.Fatalf("stall = %+v", record.Stall)
	}
	if fake.cancelled != 1 {
		t.Errorf("the stalled task was cancelled %d times, want 1", fake.cancelled)
	}
	if !strings.Contains(record.Row(), "stalled") {
		t.Errorf("row = %s", record.Row())
	}
}

func TestAnUnanswerableStallEndsTheConditionAtTheGrace(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true

	at := &clock{at: time.Date(2026, 9, 3, 11, 0, 0, 0, time.UTC), step: 5 * time.Second}
	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: time.Hour, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "hooky", Goal: "Two tickets to Coyote v Acme."}})
	if err != nil {
		t.Fatal(err)
	}
	record := records[0]
	if record.Status != StatusStalled || record.Stall == nil {
		t.Fatalf("status = %q, stall = %+v", record.Status, record.Stall)
	}
	if record.WallMs > StallGrace.Milliseconds()+30_000 {
		t.Errorf("the condition took %s: the grace is %s and the wall an hour",
			record.Wall, StallGrace)
	}
}

func TestAnAnsweredStallIsWatchedOn(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true
	at := &clock{at: time.Date(2026, 9, 3, 11, 0, 0, 0, time.UTC), step: time.Minute}
	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 30 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "hooky", Goal: "Two tickets.",
		Answer: []Reply{{When: "showing", Text: "the 7:20"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Status != StatusClosed {
		t.Fatalf("status = %q, stall = %+v", records[0].Status, records[0].Stall)
	}
	if len(fake.posted) != 1 || str(fake.posted[0]["text"]) != "the 7:20" {
		t.Errorf("%d messages were said: %+v", len(fake.posted), fake.posted)
	}
}

func TestATaskStillRunningAtTheWallIsUnfinished(t *testing.T) {
	fake := newAgent(t)
	fake.closeOn = 1000
	at := &clock{at: time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC), step: time.Minute}
	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 2 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "tonight", Goal: "What's on?"}})
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Status != StatusUnfinished || records[0].Stall != nil {
		t.Errorf("status = %q, stall = %+v", records[0].Status, records[0].Stall)
	}
	if fake.cancelled != 1 {
		t.Errorf("an unfinished task was cancelled %d times, want 1", fake.cancelled)
	}
}

func TestAConditionsOwnWaitOverridesTheRuns(t *testing.T) {

	short := newAgent(t)
	short.closeOn = 6
	at := &clock{at: time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC), step: time.Minute}
	records, err := Run(context.Background(), Options{
		Server: short.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 2 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "denver", Goal: "Find the flight and remind me."}})
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Status != StatusUnfinished {
		t.Fatalf("status on the run's own wall = %q", records[0].Status)
	}

	long := newAgent(t)
	long.closeOn = 6
	at = &clock{at: time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC), step: time.Minute}
	records, err = Run(context.Background(), Options{
		Server: long.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 2 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "denver", Goal: "Find the flight and remind me.", Wait: "30m"}})
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Status != StatusClosed {
		t.Errorf("status on the condition's own wall = %q, want closed", records[0].Status)
	}
	if long.reads < 6 {
		t.Errorf("the thread was read %d times, want the six the task needed", long.reads)
	}
}

func TestAConditionsWaitIsADuration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trials.json")
	for _, bad := range []string{`"eight minutes"`, `"0s"`, `"-2m"`} {
		wrote(t, path, `[{"name":"denver","goal":"find the flight","wait":`+bad+`}]`)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "`wait`") {
			t.Errorf("wait %s loaded: %v", bad, err)
		}
	}
	wrote(t, path, `[{"name":"denver","goal":"find the flight","wait":"8m"}]`)
	trials, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := trials[0].wall(20 * time.Minute); got != 8*time.Minute {
		t.Errorf("wall = %s, want 8m", got)
	}

	if got := (Trial{}).wall(20 * time.Minute); got != 20*time.Minute {
		t.Errorf("a condition with no wall of its own = %s", got)
	}
}

func TestOnlyPicksConditionsByNameAndRefusesAMiss(t *testing.T) {
	loaded := []Trial{{Name: "captcha"}, {Name: "code-sent"}, {Name: "double-room"}}
	whole, err := Only(loaded, nil)
	if err != nil || len(whole) != 3 {
		t.Fatalf("no names is not the whole file: %d, %v", len(whole), err)
	}
	one, err := Only(loaded, []string{"code-sent"})
	if err != nil || len(one) != 1 || one[0].Name != "code-sent" {
		t.Fatalf("only = %+v, %v", one, err)
	}
	if _, err := Only(loaded, []string{"code-sent", "no-such-thing"}); err == nil ||
		!strings.Contains(err.Error(), "no-such-thing") {
		t.Errorf("err = %v", err)
	}
}

func TestKeepLeavesAStalledTaskAlone(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true
	at := &clock{at: time.Date(2026, 9, 3, 11, 0, 0, 0, time.UTC), step: time.Minute}
	if _, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 2 * time.Minute, Keep: true, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "hooky", Goal: "Two tickets."}}); err != nil {
		t.Fatal(err)
	}
	if fake.cancelled != 0 {
		t.Errorf("--keep cancelled the task anyway")
	}
}

func TestATrialsFileIsAJSONArray(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trials.json")
	if err := os.WriteFile(path, []byte(
		`[{"name":"tonight","goal":"What's on?"},{"goal":"Find pad thai."}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	trials, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 2 || trials[0].Name != "tonight" {
		t.Fatalf("trials = %+v", trials)
	}

	if trials[1].Name != "find-pad-thai" {
		t.Errorf("name = %q", trials[1].Name)
	}
}

func TestTheDefaultTrialsFileIsReadable(t *testing.T) {
	root := filepath.Join("..", "..")
	trials, err := Load(filepath.Join(root, "trials", "default.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"tonight", "pad-thai", "ten-emails", "reminder-at-6", "two-messages"}
	if len(trials) != len(want) {
		t.Fatalf("trials = %d, want %d", len(trials), len(want))
	}
	names := []string{}
	for _, trial := range trials {
		names = append(names, trial.Name)
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("names = %v", names)
	}
	body, filename, err := trials[2].Sources[0].body(root)
	if err != nil {
		t.Fatalf("the quarterly report is not where the trials file says: %v", err)
	}
	if filename != "quarterly-report.md" || !strings.Contains(body, "Fernwood Supply Co.") {
		t.Errorf("source = %q / %q", filename, clip(body, 60))
	}
}

func round(value float64) float64 {
	return float64(int(value*1000+0.5)) / 1000
}

func TestAConditionAnswersTheQuestionItDeclaredAnAnswerTo(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true
	out := &strings.Builder{}
	at := &clock{at: time.Date(2026, 9, 8, 22, 0, 0, 0, time.UTC), step: time.Minute}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 5 * time.Minute, Stdout: out, Now: at.now,
	}, []Trial{{
		Name: "code-sent", Goal: "Sign in and tell me it worked.",
		Answer: []Reply{{When: "showing", Text: "9:40 PM"}},
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(fake.posted) != 1 {
		t.Fatalf("the ask was answered %d times: %+v", len(fake.posted), fake.posted)
	}
	if got := str(fake.posted[0]["text"]); got != "9:40 PM" {
		t.Errorf("what was said = %q", got)
	}

	record := records[0]
	if record.Status != StatusClosed || record.Stall != nil {
		t.Fatalf("status = %q, stall = %+v", record.Status, record.Stall)
	}
	if fake.cancelled != 0 {
		t.Errorf("an answered task was cancelled %d times", fake.cancelled)
	}
	if !strings.Contains(out.String(), `said "9:40 PM"`) {
		t.Errorf("the terminal does not say what was answered:\n%s", out.String())
	}
}

func TestTheAnswerIsPickedByWhatWasAsked(t *testing.T) {
	condition := Trial{Answer: []Reply{
		{When: "19.16", Text: "Yes, book it at the new price."},
		{When: "", Text: "Yes, book it."},
	}}
	for asked, want := range map[string]string{
		"The room is now $19.16. Book it?": "Yes, book it at the new price.",
		"The room is $18.16. Book it?":     "Yes, book it.",
		"Shall I book it?":                 "Yes, book it.",
	} {
		got, ready := condition.replyTo(asked)
		if !ready || got != want {
			t.Errorf("%q was answered %q (ready %v), want %q", asked, got, ready, want)
		}
	}

	if _, ready := (Trial{}).replyTo("Book it?"); ready {
		t.Error("a condition with no answers answered one")
	}
}

func TestAnAskWithNoDeclaredAnswerIsNotAnswered(t *testing.T) {
	fake := newAgent(t)
	fake.stall = true
	at := &clock{at: time.Date(2026, 9, 8, 22, 0, 0, 0, time.UTC), step: time.Minute}
	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Out: t.TempDir(), Poll: time.Millisecond,
		Wait: 3 * time.Minute, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{
		Name: "two-rooms", Goal: "Book a private room for one.",

		Answer: []Reply{{When: "rewards number", Text: "RR-40318827"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.posted) != 0 {
		t.Fatalf("something was said: %+v", fake.posted)
	}

	if records[0].Status != StatusStalled || records[0].Stall == nil {
		t.Fatalf("status = %q, stall = %+v", records[0].Status, records[0].Stall)
	}
	if records[0].Stall.Kind != "ask" {
		t.Errorf("stall = %+v", records[0].Stall)
	}
}

func TestAnAnswerNeedsBothHalves(t *testing.T) {

	for name, file := range map[string]string{
		"no text": `[{"name":"code-sent","goal":"Sign in.","answer":[{"when":"code"}]}]`,
	} {
		path := filepath.Join(t.TempDir(), "trials.json")
		if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Load(path)
		if err == nil {
			t.Errorf("%s: it loaded", name)
			continue
		}
		if !strings.Contains(err.Error(), "code-sent") {
			t.Errorf("%s: the condition is not named in %q", name, err)
		}
	}
}

func TestAGoalTakesANumberOffTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trials.json")
	if err := os.WriteFile(path, []byte(
		`[{"name":"ring","goal":"Call ${A_TEST_NUMBER} and ask about the delivery."}]`),
		0o600); err != nil {
		t.Fatal(err)
	}

	trials, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(trials[0].Goal, "${A_TEST_NUMBER}") {
		t.Errorf("an unset variable became %q", trials[0].Goal)
	}
	t.Setenv("A_TEST_NUMBER", "+15615550100")
	trials, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if trials[0].Goal != "Call +15615550100 and ask about the delivery." {
		t.Errorf("the goal is %q", trials[0].Goal)
	}
}
