package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const testToken = "test-token"

type client struct {
	t      *testing.T
	server *Server
	core   *core.Core
	store  *store.Store
	dir    string
}

func newClient(t *testing.T, rules ...model.MockRule) *client {
	t.Helper()
	return newClientIn(t, t.TempDir(), rules...)
}

func newClientIn(t *testing.T, dir string, rules ...model.MockRule) *client {
	t.Helper()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	t.Setenv(model.EnvProvider, model.ProviderMock)
	models := model.NewRegistry(keyvault{db})

	if len(rules) > 0 {
		models.MockRules = append(rules,

			model.MockRule{
				When: browserBrief, Unless: `name="spawn"`, Times: 1,
				Call: model.Calls(schema.SpawnTool,
					`{"title":"The order page","brief":"`+browserBrief+`"}`),
			},
			workerGoing(),
			model.MockRule{
				When: browserBrief, Unless: `name="browser_open"`, Times: 1,
				Call: model.Calls("browser_open",
					`{"url": "https://supplier.example/order", "why": "the page"}`),
			},

			rootFinish(),

			model.DeskWrites(map[string]string{"$DOC": "A day."}),
		)
	}

	fake := browser.NewFake()
	loop := core.New(db, models, fake)
	ctx := &Context{
		Config: Config{DataDir: dir, Token: testToken},
		Store:  db, Models: models, Core: loop, Browser: fake,
	}
	t.Cleanup(func() { loop.Wait() })
	return &client{t: t, server: New(ctx), core: loop, store: db, dir: dir}
}

type momentSpy struct {
	moments chan notify.Moment
}

func (p *momentSpy) Say(moment notify.Moment) {
	select {
	case p.moments <- moment:
	default:
	}
}

func watchMoments(t *testing.T, c *client) *momentSpy {
	t.Helper()
	held := &momentSpy{moments: make(chan notify.Moment, 16)}
	c.core.Reach(held)
	return held
}

func (p *momentSpy) next(t *testing.T) notify.Moment {
	t.Helper()
	select {
	case moment := <-p.moments:
		return moment
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the owner's phone")
		return notify.Moment{}
	}
}

func (p *momentSpy) silent(t *testing.T) {
	t.Helper()
	select {
	case extra := <-p.moments:
		t.Errorf("a further message reached the owner's phone: %+v", extra)
	default:
	}
}

func rootFinish() model.MockRule {
	return model.MockRule{When: "You are errata-agent", Reply: "Nothing to do here."}
}

const theOrderPage = "<brief>\nThe order page"

func spawns(title, brief string) []model.MockRule {
	return []model.MockRule{
		{
			When: brief, Unless: `name="spawn"`, Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"`+title+`","brief":"`+brief+`"}`),
		},
		workerGoing(),
	}
}

func dismisses(when string) []model.MockRule {
	return []model.MockRule{
		{When: when, Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		{When: `name="dismiss"`, Times: 1, Reply: "That is done."},
	}
}

func workerGoing() model.MockRule {
	return model.MockRule{
		When: `{"status":"ok","worker":"`, Times: 1, Reply: "On it.",
	}
}

func waitUntilTrue(t *testing.T, what string, done func() bool) {
	t.Helper()
	for i := 0; i < 600; i++ {
		if done() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waited for %s and it never happened", what)
}

func allThreads(t *testing.T, c *client) []core.Thread {
	t.Helper()
	tasks, err := c.store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	out := []core.Thread{}
	for _, task := range tasks {
		out = append(out, c.thread(task.ID))
	}
	return out
}

func hired(t *testing.T, thread core.Thread) store.Step {
	t.Helper()
	for _, step := range thread.Steps {
		if spawned, _ := step.Meta[runner.MetaSpawned].(bool); spawned {
			return step
		}
	}
	t.Fatalf("no worker was spawned; steps = %+v", thread.Steps)
	return store.Step{}
}

func hiredOne(thread core.Thread, status store.StepStatus) bool {
	found := 0
	for _, step := range thread.Steps {
		if spawned, _ := step.Meta[runner.MetaSpawned].(bool); spawned &&
			step.Status == status {
			found++
		}
	}
	return found == 1
}

func (c *client) do(method, path string, body any, want int, into any) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	if rec.Code != want {
		c.t.Fatalf("%s %s = %d (want %d): %s", method, path, rec.Code, want, rec.Body.String())
	}
	if into != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, rec.Body.String())
		}
	}
}

func (c *client) errorFrom(method, path string, body any, want int) string {
	c.t.Helper()
	var out struct {
		Error string `json:"error"`
	}
	c.do(method, path, body, want, &out)
	return out.Error
}

func (c *client) raw(method, path string) string {
	c.t.Helper()
	rec := record(c.server, newRequest(method, path))
	return rec.Body.String()
}

func newRequest(method, path string) *http.Request {
	req := authless(method, path)
	req.Header.Set("Authorization", "Bearer "+testToken)
	return req
}

func authless(method, path string) *http.Request {
	return httptest.NewRequest(method, path, bytes.NewReader(nil))
}

func record(server *Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	return rec
}

func statusOf(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	rec := record(srv, newRequest(http.MethodGet, "/status"))
	if rec.Code != http.StatusOK {
		t.Fatalf("/status answered %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (c *client) thread(taskID string) core.Thread {
	c.t.Helper()
	var thread core.Thread
	c.do(http.MethodGet, "/tasks/"+taskID, nil, http.StatusOK, &thread)
	return thread
}

const waitPatience = 30 * time.Second

func (c *client) waitFor(taskID, what string, ok func(core.Thread) bool) core.Thread {
	c.t.Helper()
	deadline := time.Now().Add(waitPatience)
	var thread core.Thread
	for time.Now().Before(deadline) {
		thread = c.thread(taskID)
		if ok(thread) {
			return thread
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatalf("timed out waiting for %s; task is %s with %d steps.%s",
		what, thread.Task.Status, len(thread.Steps), failures(thread.Events))
	return thread
}

func (c *client) ingest(goal string) store.Task {
	c.t.Helper()
	return c.over(goal, map[string]any{})
}

func (c *client) capped(goal string, tokenCap int64) store.Task {
	c.t.Helper()
	return c.over(goal, map[string]any{"token_cap": tokenCap})
}

func (c *client) over(goal string, constraints map[string]any) store.Task {
	c.t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "quarterly-report.md"))
	if err != nil {
		c.t.Fatal(err)
	}
	var source store.Artifact
	c.do(http.MethodPost, "/sources", map[string]any{
		"title": "Fernwood Supply Co. — Q2 2026", "filename": "quarterly-report.md",
		"body": string(body),
	}, http.StatusOK, &source)

	var task store.Task
	c.do(http.MethodPost, "/tasks", map[string]any{
		"goal": goal, "constraints": constraints, "sourceIds": []string{source.ID},
	}, http.StatusOK, &task)
	return task
}

func (c *client) standing(thread core.Thread) bool {
	for _, step := range thread.Steps {
		if step.Status == store.StepClaimed && c.core.Runner.Relay.Waiting(step.ID) {
			return true
		}
	}
	return false
}

const firstTaskAsk = "recommend where the Q3 ad budget should go, and put the spend to me"

func firstTaskScript() []model.MockRule {
	return []model.MockRule{

		{When: firstTaskAsk, Unless: "<call_output",
			Call: model.Calls(schema.SearchRecord, `{"query":"roas by channel instagram","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},
		{When: firstTaskAsk, Unless: `name="write"`,
			Call: model.Calls(schema.WriteTool, `{
"path": "q3-ad-budget-memo.md",
"content": "## Recommendation\n\nMove $500 of monthly ad budget from Search to Instagram for Q3.\n\n## Why\n\nInstagram returned 4.1x on $46,000 of spend in Q2, the highest return of any paid channel. Search returned 2.2x on $184,000.\n\n## What to watch\n\nInstagram ROAS at four weeks. If it drops below 3.0x, the shift comes back."}`)},

		{When: `name="write"`, Times: 1, Call: tellCall(
			"The memo is written. Put $500.00 of Q3 ad budget into Instagram " +
				"Ads, on the account already on file — it is spent as the campaign " +
				"runs and it is not refundable. Shall I?")},
		{When: `name="write"`, Times: 1, Reply: ""},

		{When: "yes, go ahead", Times: 1, Call: tellCall(
			"Done — $500.00 of Instagram spend is placed for Q3.")},
		{When: "yes, go ahead", Times: 1, Reply: ""},
	}
}

func TestTheFirstTaskEndToEnd(t *testing.T) {
	c := newClient(t, firstTaskScript()...)
	task := c.ingest(firstTaskAsk)
	c.core.Wait()
	thread := c.thread(task.ID)

	if len(thread.Steps) != 1 {
		t.Fatalf("steps = %d, want the one the task opened with", len(thread.Steps))
	}
	kinds := map[store.StepKind]int{}
	for _, step := range thread.Steps {
		kinds[step.Kind]++
		if step.Summary == "" {
			t.Errorf("step %s (%s) landed with no summary", step.ID, step.Status)
		}
	}

	if kinds[store.KindLoop] != 1 {
		t.Errorf("loop steps = %d, want 1 (kinds %v)", kinds[store.KindLoop], kinds)
	}

	byKind := map[store.ArtifactKind][]store.Artifact{}
	for _, a := range thread.Artifacts {
		byKind[a.Kind] = append(byKind[a.Kind], a)
	}
	if len(byKind[store.KindSource]) != 1 {
		t.Errorf("sources = %d", len(byKind[store.KindSource]))
	}
	if len(byKind[store.KindFile]) != 1 {
		t.Errorf("files = %d, want the memo", len(byKind[store.KindFile]))
	}

	said, err := core.Answer(c.store, task.ID)
	if err != nil || !strings.Contains(said, "$500.00 of Q3 ad budget") {
		t.Fatalf("the words the owner got = %q (%v)", said, err)
	}

	c.say("yes, go ahead")
	c.core.Wait()

	heard := []string{}
	for _, event := range c.channelEvents(t, runner.EventStepTold) {
		id, _ := event["artifact"].(string)
		answer, err := c.store.GetArtifact(id)
		if err != nil {
			t.Fatal(err)
		}
		heard = append(heard, answer.Body)
	}
	if len(heard) != 2 ||
		!strings.Contains(heard[len(heard)-1], "$500.00 of Instagram spend is placed") {
		t.Errorf("what the owner heard back = %q", heard)
	}

	types := eventTypes(c.thread(task.ID).Events)
	for _, want := range []string{
		core.EventTaskCreated, core.EventWorkBegun,
		runner.EventToolCalled, runner.EventRequestCompleted,
	} {
		if !types[want] {
			t.Errorf("no %s event; the log has %v", want, sortedKeys(types))
		}
	}
}

func TestEveryModelAndToolCallIsOnTheTurnLog(t *testing.T) {
	c := newClient(t, firstTaskScript()...)
	task := c.ingest(firstTaskAsk)
	c.core.Wait()
	thread := c.thread(task.ID)

	turns := c.turns("/tasks/" + task.ID + "/turns")

	if len(turns) < 4 {
		t.Fatalf("turns = %d, want one per model call and per tool", len(turns))
	}
	models, toolCalls := 0, 0
	for _, turn := range turns {
		switch turn.Kind {
		case turnlog.KindModel:
			models++

			if turn.Prompt == "" {
				t.Errorf("turn %d carries no prompt", turn.N)
			}
			if turn.System == "" {
				t.Errorf("turn %d carries no system prompt", turn.N)
			}
		case turnlog.KindTool:
			toolCalls++
			if turn.ToolName == "" || turn.ToolOutput == "" {
				t.Errorf("tool turn %d carries no name or no output", turn.N)
			}
		case turnlog.KindItem:

		default:
			t.Errorf("turn %d is a %q", turn.N, turn.Kind)
		}
	}
	if toolCalls == 0 {
		t.Error("the reader's search is not on the log")
	}

	read := thread.Steps[0]
	own := c.turns("/steps/" + read.ID + "/turns")
	if len(own) < 2 {
		t.Fatalf("the step's log has %d turns, want the calls it made", len(own))
	}
	above := 0
	for i, turn := range own {
		if turn.N != i+1 {
			t.Errorf("turn numbering = %d at position %d", turn.N, i)
		}
		if turn.Kind == turnlog.KindModel &&
			turn.Seat != turnlog.SeatWorker && turn.Seat != turnlog.SeatAgent {
			above++
		}
	}

	if above != 0 {
		t.Errorf("turns above the work on the step's log = %d, want none", above)
	}
}

func (c *client) turns(path string) []turnlog.Turn {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		c.t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/x-ndjson" {
		c.t.Errorf("content type = %q", got)
	}
	out := []turnlog.Turn{}
	scanner := bufio.NewScanner(bytes.NewReader(rec.Body.Bytes()))
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var turn turnlog.Turn
		if err := json.Unmarshal([]byte(line), &turn); err != nil {
			c.t.Fatalf("%s: %v in %q", path, err, line)
		}
		out = append(out, turn)
	}
	return out
}

func failures(events []store.Event) string {
	var b strings.Builder
	for _, e := range events {
		if e.Type != runner.EventRequestFailed {
			continue
		}
		fmt.Fprintf(&b, "\n  %s: %s", e.Type, e.Payload)
	}
	return b.String()
}

func eventTypes(events []store.Event) map[string]bool {
	out := map[string]bool{}
	for _, e := range events {
		out[e.Type] = true
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func indexOf(events []store.Event, eventType string) int {
	for i, e := range events {
		if e.Type == eventType {
			return i
		}
	}
	return len(events) + 1
}

func TestStatusSaysWhichProviderIsLiveAndWhetherWeAreSignedIn(t *testing.T) {
	c := newClient(t)
	var st struct {
		Provider string `json:"provider"`
		Label    string `json:"label"`
		SignedIn bool   `json:"signedIn"`
		Tools    bool   `json:"tools"`
	}
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &st)
	if st.Provider != model.ProviderMock || st.SignedIn || st.Label != "mock" {
		t.Fatalf("status = %+v with nothing signed in", st)
	}

	if !st.Tools {
		t.Error("status says the selected provider cannot run a worker step")
	}

	t.Setenv(model.EnvProvider, "")
	c.do(http.MethodPost, "/provider-keys", map[string]any{
		"provider": model.ProviderCodexOAuth,
		"label":    model.CodexOAuthLabel,
		"secret": model.CodexCredentials{
			AccessToken: "access-1", RefreshToken: "refresh-1", AccountID: "acct-1",
		}.JSON(),
	}, http.StatusOK, nil)

	c.do(http.MethodGet, "/status", nil, http.StatusOK, &st)
	if st.Provider != model.ProviderCodexOAuth || !st.SignedIn || !st.Tools {
		t.Fatalf("status = %+v after signing in", st)
	}
	if st.Label != "Codex (signed in)" {
		t.Errorf("label = %q — it is what the page's header shows", st.Label)
	}

	var accounts []store.Account
	c.do(http.MethodGet, "/credentials", nil, http.StatusOK, &accounts)
	if len(accounts) != 0 {
		t.Errorf("a model provider's key turned up in the Accounts list: %+v", accounts)
	}

	var listed []store.ProviderKey
	c.do(http.MethodGet, "/provider-keys", nil, http.StatusOK, &listed)
	if len(listed) != 1 {
		t.Fatalf("provider keys = %+v", listed)
	}
	raw := record(c.server, newRequest(http.MethodGet, "/provider-keys")).Body.String()
	if strings.Contains(raw, "access-1") || strings.Contains(raw, "refresh-1") {
		t.Errorf("the credential list carries the secret: %s", raw)
	}
}
