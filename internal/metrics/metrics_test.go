package metrics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	vaultlog "errata-agent/internal/vault"
)

func at(minute, second int) string {
	return time.Date(2026, 9, 4, 20, minute, second, 0, time.UTC).
		Format("2006-01-02T15:04:05.000") + "Z"
}

func event(kind, when, step string, payload map[string]any) store.Event {
	raw, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	e := store.Event{Type: kind, At: when, Payload: raw}
	if step != "" {
		e.StepID = &step
	}
	return e
}

func scripted() (store.Task, []store.Step, []store.Event, core.Usage) {
	closed := at(10, 0)
	task := store.Task{ID: "t64", Goal: "Book the room at the test site.",
		Status: store.TaskClosed, CreatedAt: at(0, 0), ClosedAt: &closed}
	steps := []store.Step{
		{ID: "s1", TaskID: "t64", Kind: store.KindWorker, Title: "Read the page",
			Status: store.StepDone, Summary: "Read it.",
			Usage: store.Usage{ModelCalls: 2, WallMs: 30_000}},
		{ID: "s2", TaskID: "t64", Kind: store.StepKind("browser"), Title: "Book it",
			Status: store.StepDone, Summary: "Booked.",
			Usage: store.Usage{ModelCalls: 4, ToolCalls: 1, Actions: 3, WallMs: 200_000}},
	}
	usage := core.Usage{Steps: []core.StepUsage{
		{Title: "Planning and re-planning", Kind: "orchestrator",
			Usage: store.Usage{ModelCalls: 3, InputTokens: 20_000,
				CacheReadTokens: 5_000, OutputTokens: 1_000, WallMs: 20_000}},
		{StepID: "s1", Kind: "worker", Title: "Read the page", Status: "done",
			Usage: steps[0].Usage},
		{StepID: "s2", Kind: "browser", Title: "Book it", Status: "done",
			Usage: steps[1].Usage},
	}}
	for _, row := range usage.Steps {
		usage.Total.Usage.Add(row.Usage)
	}
	events := []store.Event{
		event(core.EventTaskCreated, at(0, 0), "", map[string]any{"goal": task.Goal}),
		event(runner.EventRequestCompleted, at(0, 5), "", map[string]any{
			"role": "orchestrator", "durationMs": 5_000}),
		event(runner.EventStepClaimed, at(0, 10), "s1", map[string]any{"kind": "worker"}),
		event(runner.EventRequestCompleted, at(0, 20), "s1", map[string]any{
			"role": "worker", "durationMs": 10_000, "model": "gpt-5.6-sol",
			"inputTokens": 20_000, "cachedTokens": 10_000, "outputTokens": 400}),
		event(runner.EventStepFinished, at(0, 40), "s1", map[string]any{"status": "done"}),

		event(runner.EventStepClaimed, at(1, 0), "s2", map[string]any{"kind": "browser"}),
		event(runner.EventBrowserIntent, at(1, 5), "s2", map[string]any{
			"tool": "look", "detail": "look()"}),
		event(runner.EventBrowserAddressed, at(1, 6), "s2", map[string]any{
			"refs": 24, "found": 3, "ms": 900}),
		event(runner.EventBrowserResult, at(1, 7), "s2", map[string]any{
			"tool": "look", "durationMs": 1_000, "foundBy": "role"}),
		event(runner.EventBrowserIntent, at(1, 20), "s2", map[string]any{"tool": "fill"}),
		event(runner.EventBrowserResult, at(1, 22), "s2", map[string]any{
			"tool": "fill", "durationMs": 2_000, "foundBy": "id"}),
		event(runner.EventBrowserIntent, at(1, 30), "s2", map[string]any{"tool": "press"}),
		event(runner.EventBrowserResult, at(1, 31), "s2", map[string]any{
			"tool": "press", "durationMs": 1_000, "foundBy": "focused"}),
		event(runner.EventRequestCompleted, at(2, 0), "s2", map[string]any{
			"role": "worker", "durationMs": 60_000, "model": "gpt-5.6-sol",
			"inputTokens": 10_000, "cachedTokens": 10_000, "outputTokens": 200}),
		event(runner.EventRequestCompleted, at(3, 0), "s2", map[string]any{
			"role": "reviewer", "durationMs": 5_000}),
		event(runner.EventUnexpressed, at(3, 1), "s2", map[string]any{"function": "write"}),
		event(runner.EventStepFinished, at(9, 30), "s2", map[string]any{"status": "done"}),
		event(core.EventTaskClosed, at(10, 0), "", map[string]any{}),
	}
	return task, steps, events, usage
}

func TestTheRollupCountsWhatTheRecordSays(t *testing.T) {
	t.Setenv(model.EnvModel, "gpt-5.6-sol")
	db := opened(t)
	task, steps, events, usage := scripted()
	out := count(db, task, steps, events, usage)

	if out.ID != "t64" || out.Status != "closed" {
		t.Fatalf("identity = %+v", out)
	}

	if out.WallMs != 600_000 {
		t.Errorf("wall = %d, want 600000", out.WallMs)
	}
	if out.Calls != 4 {
		t.Errorf("calls = %d, want 4", out.Calls)
	}

	if out.CallsByRole["orchestrator"] != 1 || out.CallsByRole["worker"] != 2 ||
		out.CallsByRole["reviewer"] != 1 {
		t.Errorf("callsByRole = %v", out.CallsByRole)
	}
	if out.ToolCalls != 1 || out.Actions != 3 {
		t.Errorf("tools = %d, actions = %d", out.ToolCalls, out.Actions)
	}
	if out.KeyPresses != 1 || out.Typed != 1 || out.Looks != 1 {
		t.Errorf("keys = %d, typed = %d, looks = %d", out.KeyPresses, out.Typed, out.Looks)
	}
	if out.Unexpressed != 1 {
		t.Errorf("unexpressed = %d", out.Unexpressed)
	}
	if out.Steps != 2 || out.StepsByKind["browser"] != 1 || out.StepsByKind["worker"] != 1 {
		t.Errorf("steps = %d, by kind %v", out.Steps, out.StepsByKind)
	}

	if out.FoundBy["role"] != 1 || out.FoundBy["id"] != 1 || out.FoundBy["focused"] != 1 {
		t.Errorf("foundBy = %v", out.FoundBy)
	}
	if (out.Addressed != Addressed{Actions: 1, Found: 3, MS: 900}) {
		t.Errorf("addressed = %+v", out.Addressed)
	}
	if out.InputTokens != 20_000 || out.CachedTokens != 5_000 || out.OutputTokens != 1_000 {
		t.Errorf("tokens = %d/%d/%d", out.InputTokens, out.CachedTokens, out.OutputTokens)
	}

	if got := round(out.CostUSD); got != 0.082 {
		t.Errorf("cost = %v, want 0.082", got)
	}

	split := out.WallSplit
	if split.Model != 80_000 {
		t.Errorf("model = %d, want 80000", split.Model)
	}
	if split.Browser != 4_000 {
		t.Errorf("browser = %d, want 4000", split.Browser)
	}

	if split.Tools != 20_000+131_000 {
		t.Errorf("tools = %d, want 151000", split.Tools)
	}
	if split.Dispatch != 20_000 {
		t.Errorf("dispatch = %d, want 20000", split.Dispatch)
	}
	if sum := split.Model + split.Browser + split.Tools + split.Dispatch +
		split.Other; sum != out.WallMs {
		t.Errorf("the split sums to %d, not the wall's %d", sum, out.WallMs)
	}

	if len(out.StepsDetail) != 2 {
		t.Fatalf("stepsDetail = %+v", out.StepsDetail)
	}
	if out.StepsDetail[1].ID != "s2" || out.StepsDetail[1].Actions != 3 ||
		out.StepsDetail[1].Summary != "Booked." {
		t.Errorf("the browser step = %+v", out.StepsDetail[1])
	}
}

func TestAQueuedBrowserStepIsDispatchAndNotTheOwnersWait(t *testing.T) {
	db := opened(t)
	task := store.Task{ID: "t1", Status: store.TaskClosed, CreatedAt: at(0, 0)}
	closed := at(10, 0)
	task.ClosedAt = &closed
	steps := []store.Step{{ID: "s1", TaskID: "t1", Kind: store.StepKind("browser"),
		Title: "Book it", Status: store.StepDone,
		Usage: store.Usage{WallMs: 60_000}}}
	events := []store.Event{
		event(runner.EventBrowserWaited, at(1, 0), "s1", map[string]any{
			"for": "sess_1", "ms": 12_000}),
	}
	out := count(db, task, steps, events, core.Usage{})
	if out.WallSplit.Dispatch != 12_000 {
		t.Errorf("dispatch = %d, want the 12s it stood in line", out.WallSplit.Dispatch)
	}

	if out.WallSplit.Tools != 48_000 {
		t.Errorf("tools = %d, want the step's wall less the wait", out.WallSplit.Tools)
	}
}

func TestTheRollupReadsATaskOutOfTheStore(t *testing.T) {
	db := opened(t)
	task, err := db.CreateTask("Book the room at the test site.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.StepKind("browser"),
		Title: "Book it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddStepUsage(step.ID, store.Usage{ModelCalls: 4, Actions: 3,
		InputTokens: 30_000, OutputTokens: 2_000, WallMs: 60_000}); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(step.ID, store.StepDone, "Booked.", ""); err != nil {
		t.Fatal(err)
	}
	if err := db.Append(runner.EventBrowserIntent,
		store.EventIDs{TaskID: task.ID, StepID: step.ID},
		map[string]any{"tool": "press"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Append(runner.EventRequestCompleted,
		store.EventIDs{TaskID: task.ID, StepID: step.ID},
		map[string]any{"role": "worker", "durationMs": 1_000}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}

	out, err := ForTask(db, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != task.ID || out.Status != "closed" || out.Steps != 1 {
		t.Fatalf("rollup = %+v", out)
	}
	if out.Calls != 1 || out.KeyPresses != 1 || out.Actions != 3 {
		t.Errorf("calls = %d, keys = %d, actions = %d", out.Calls, out.KeyPresses, out.Actions)
	}
	if out.InputTokens != 30_000 || out.OutputTokens != 2_000 {
		t.Errorf("tokens = %d/%d", out.InputTokens, out.OutputTokens)
	}

	all, err := All(db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != task.ID {
		t.Fatalf("all = %+v", all)
	}

	tomorrow, _ := ParseTime(time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339))
	later, err := All(db, Options{Since: tomorrow})
	if err != nil {
		t.Fatal(err)
	}
	if len(later) != 0 {
		t.Errorf("a task created today survived a filter from the day after tomorrow")
	}
}

func TestTheTablesSayTheNumbers(t *testing.T) {
	t.Setenv(model.EnvModel, "gpt-5.6-sol")
	db := opened(t)
	task, steps, events, usage := scripted()
	out := count(db, task, steps, events, usage)
	out.Label, out.Condition = "ablation B", "checkout-expiry"

	rollup := Rollup(out)
	for _, want := range []string{"t64", "closed", "calls 4", "orchestrator 1",
		"keys 1", "wall", "dispatch", "found by", "steps", "s2", "browser"} {
		if !strings.Contains(rollup, want) {
			t.Errorf("the rollup does not say %q:\n%s", want, rollup)
		}
	}
	table := TasksTable([]Task{out})
	for _, want := range []string{"id", "keys", "first-try", "t64", "10m"} {
		if !strings.Contains(table, want) {
			t.Errorf("the table does not say %q:\n%s", want, table)
		}
	}
	if TasksTable(nil) != "No tasks." {
		t.Errorf("an empty table = %q", TasksTable(nil))
	}
}

func opened(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func round(value float64) float64 {
	return float64(int(value*1000+0.5)) / 1000
}

func wasteful() (store.Task, []store.Step, []store.Event, core.Usage) {
	closed := at(10, 0)
	task := store.Task{ID: "t65", Goal: "Press the thing.", Status: store.TaskClosed,
		CreatedAt: at(0, 0), ClosedAt: &closed}
	claimed, finished := at(0, 10), at(5, 0)
	steps := []store.Step{
		{ID: "s1", TaskID: "t65", Kind: store.StepKind("browser"), Title: "Press it",
			Status: store.StepDone, Summary: "Pressed.", ClaimedAt: &claimed,
			FinishedAt: &finished,
			Usage:      store.Usage{ModelCalls: 4, Actions: 4, WallMs: 100_000}},
	}
	usage := core.Usage{Steps: []core.StepUsage{
		{StepID: "s1", Kind: "browser", Title: "Press it", Status: "done",
			Usage: steps[0].Usage},
	}}
	for _, row := range usage.Steps {
		usage.Total.Usage.Add(row.Usage)
	}

	press := `press {"element":"the Book Now button","at":"id=book"}`
	pressAgain := `press {"at":"id=book","element":"the Book Now button","nth":null}`
	events := []store.Event{
		event(core.EventTaskCreated, at(0, 0), "", map[string]any{"goal": task.Goal}),
		event(runner.EventStepClaimed, at(0, 10), "s1", map[string]any{"kind": "browser"}),

		event(runner.EventRequestCompleted, at(0, 19), "s1", map[string]any{
			"role": "worker", "durationMs": 2_000}),
		event(runner.EventBrowserIntent, at(0, 20), "s1", map[string]any{
			"tool": "fill", "detail": `fill {"element":"the email box"}`}),
		event(runner.EventBrowserResult, at(0, 21), "s1", map[string]any{
			"tool": "fill", "outcome": "filled the email box (1 match)", "durationMs": 1_000,
			"foundBy": "id"}),

		event(runner.EventRequestCompleted, at(0, 29), "s1", map[string]any{
			"role": "worker", "durationMs": 2_000}),
		event(runner.EventBrowserIntent, at(0, 30), "s1", map[string]any{
			"tool": "press", "detail": press}),
		event(runner.EventBrowserResult, at(0, 31), "s1", map[string]any{
			"tool": "press", "durationMs": 1_000,
			"outcome": "nothing on this page or in any of its frames is the Book Now " +
				"button — it is not there, or it is called something else."}),

		event(runner.EventRequestCompleted, at(0, 39), "s1", map[string]any{
			"role": "worker", "durationMs": 2_000}),
		event(runner.EventBrowserIntent, at(0, 40), "s1", map[string]any{
			"tool": "press", "detail": pressAgain}),
		event(runner.EventBrowserResult, at(0, 41), "s1", map[string]any{
			"tool": "press", "durationMs": 1_000,
			"outcome": "nothing on this page or in any of its frames is the Book Now button"}),

		event(runner.EventRequestCompleted, at(0, 49), "s1", map[string]any{
			"role": "worker", "durationMs": 2_000}),
		event(runner.EventBrowserIntent, at(0, 50), "s1", map[string]any{
			"tool": "click", "detail": `click {"element":"Continue","at":"id=cancel"}`}),
		event(runner.EventBrowserResult, at(0, 51), "s1", map[string]any{
			"tool": "click", "durationMs": 1_000, "mismatch": "the Cancel button",
			"outcome": `nothing was done: id=cancel points at the Cancel button, and you ` +
				`named "Continue" — read the page again.`}),

		event(runner.EventRequestFailed, at(1, 0), "s1", map[string]any{
			"role": "worker", "reason": "unreadable_reply", "rule": "evidence_unresolved",
			"class": runner.ClassProtocol, "detail": "the finish named no evidence"}),

		event(runner.EventRequestFailed, at(1, 10), "s1", map[string]any{
			"role": "worker", "reason": runner.RuleCallFailed, "class": runner.ClassTool,
			"detail": "the model call failed"}),

		event(runner.EventRequestFailed, at(1, 20), "s1", map[string]any{
			"role": "worker", "reason": runner.RuleCallFailed,
			"class": runner.ClassCancelled, "detail": "cancelled in flight"}),
		event(runner.EventStepFinished, at(5, 0), "s1", map[string]any{"status": "done"}),
		event(core.EventTaskClosed, at(10, 0), "", map[string]any{}),
	}
	return task, steps, events, usage
}

func TestTheRollupCountsTheDoOvers(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := wasteful()
	out := count(db, task, steps, events, usage)
	waste := out.Waste

	if waste.RefusedHands != 3 {
		t.Errorf("refusedHands = %d, want 3 — the miss, the repeat of it, and the guard",
			waste.RefusedHands)
	}
	if waste.RepeatedHands != 1 {
		t.Errorf("repeatedHands = %d, want 1: the same press with a null on it is the "+
			"same press", waste.RepeatedHands)
	}
	if waste.GuardMismatches != 1 {
		t.Errorf("guardMismatches = %d, want 1", waste.GuardMismatches)
	}
	if waste.ParseRetries != 1 {
		t.Errorf("parseRetries = %d, want 1", waste.ParseRetries)
	}

	if waste.RequestFailed != 1 {
		t.Errorf("requestFailed = %d, want 1 — a cancel is not a do-over",
			waste.RequestFailed)
	}
	if waste.Clean() {
		t.Error("a task that did all that reads as clean")
	}

	if out.Actions != 4 {
		t.Fatalf("actions = %d, want 4", out.Actions)
	}
	if waste.FirstTryRate != 0.25 {
		t.Errorf("firstTryRate = %v, want 0.25", waste.FirstTryRate)
	}

	if waste.WasteCalls != 5 {
		t.Errorf("wasteCalls = %d, want 5", waste.WasteCalls)
	}

	if out.Calls != 4 {
		t.Fatalf("calls = %d, want 4", out.Calls)
	}
	if got := round(waste.WasteCallShare); got != 0.833 {
		t.Errorf("wasteCallShare = %v, want 0.833", got)
	}

	if len(out.StepsDetail) != 1 {
		t.Fatalf("stepsDetail = %+v", out.StepsDetail)
	}
	if out.StepsDetail[0].ClaimedAt != at(0, 10) ||
		out.StepsDetail[0].FinishedAt != at(5, 0) {
		t.Errorf("the step ran %q → %q", out.StepsDetail[0].ClaimedAt,
			out.StepsDetail[0].FinishedAt)
	}
}

func TestACleanRunHasNoDoOvers(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := scripted()
	out := count(db, task, steps, events, usage)

	if out.Waste.RefusedHands != 0 || out.Waste.RepeatedHands != 0 {
		t.Errorf("the scripted run wasted hands: %+v", out.Waste)
	}
	if out.Waste.FirstTryRate != 1 {
		t.Errorf("firstTryRate = %v, want 1", out.Waste.FirstTryRate)
	}

	empty := count(db, store.Task{ID: "t0", CreatedAt: at(0, 0)}, nil, nil, core.Usage{})
	if !empty.Waste.Clean() {
		t.Errorf("a task with no events = %+v", empty.Waste)
	}
	if empty.Waste.FirstTryRate != 0 {
		t.Errorf("a task with no hands has a first-try rate of %v", empty.Waste.FirstTryRate)
	}
	if got := FirstTry(empty.Waste.FirstTryRate, empty.Actions); got != "—" {
		t.Errorf("a rate over no hands prints as %q", got)
	}
}

func TestTheTablesSayTheDoOvers(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := wasteful()
	out := count(db, task, steps, events, usage)

	block := WasteBlock(out)
	for _, want := range []string{"do-overs", "refused hands", "repeated hands",
		"guard mismatches", "parse retries", "calls failed", "first time"} {
		if !strings.Contains(block, want) {
			t.Errorf("the waste block does not say %q:\n%s", want, block)
		}
	}
	if !strings.Contains(Rollup(out), "do-overs") {
		t.Error("the rollup does not carry the waste block")
	}
	clean := WasteBlock(Task{})
	if !strings.Contains(clean, "nothing was done twice") {
		t.Errorf("a clean task's block = %q", clean)
	}

	table := TasksTable([]Task{out})
	for _, want := range []string{"waste%", "first-try", "25%"} {
		if !strings.Contains(table, want) {
			t.Errorf("the table does not say %q:\n%s", want, table)
		}
	}
}

func TestAStallClosedTaskIsNotACleanClose(t *testing.T) {
	db := opened(t)
	closed := at(10, 0)
	task := store.Task{ID: "t66", Goal: "Book it.", Status: store.TaskClosed,
		CreatedAt: at(0, 0), ClosedAt: &closed}
	events := []store.Event{
		event(core.EventTaskStalledClosed, at(9, 0), "s1", map[string]any{
			"stepId": "s1", "reason": "the step failed the same way after its retry"}),
		event(core.EventTaskClosed, at(10, 0), "", map[string]any{}),
	}
	out := count(db, task, nil, events, core.Usage{})
	if !out.StalledClosed {
		t.Error("a task closed on a stall does not say so")
	}
	if out.ClosedClean() {
		t.Error("a stall counts as a clean close")
	}
	if out.StatusLine() != "closed (stalled)" {
		t.Errorf("status = %q", out.StatusLine())
	}
	if !strings.Contains(TasksTable([]Task{out}), "closed (stalled)") {
		t.Errorf("the table hides the stall:\n%s", TasksTable([]Task{out}))
	}

	plain, _, plainEvents, _ := scripted()
	done := count(db, plain, nil, plainEvents, core.Usage{})
	if !done.ClosedClean() || done.StalledClosed {
		t.Errorf("a task that finished = %q", done.StatusLine())
	}
}

func used() (store.Task, []store.Step, []store.Event, core.Usage) {
	closed := at(10, 0)
	task := store.Task{ID: "t67", Goal: "File the January claim.",
		Status: store.TaskClosed, CreatedAt: at(0, 0), ClosedAt: &closed}
	steps := []store.Step{
		{ID: "s1", TaskID: "t67", Kind: store.StepKind("browser"), Title: "File it",
			Status: store.StepDone, Meta: map[string]any{metaProfile: "claims"},
			Usage: store.Usage{ModelCalls: 3, ToolCalls: 4, Actions: 7, WallMs: 100_000}},
	}
	usage := core.Usage{Steps: []core.StepUsage{
		{StepID: "s1", Kind: "browser", Title: "File it", Status: "done",
			Usage: steps[0].Usage},
	}}
	for _, row := range usage.Steps {
		usage.Total.Usage.Add(row.Usage)
	}
	events := []store.Event{
		event(core.EventTaskCreated, at(0, 0), "", map[string]any{"goal": task.Goal}),
		event(runner.EventStepClaimed, at(0, 10), "s1", map[string]any{"kind": "browser"}),

		event(runner.EventToolCalled, at(0, 11), "s1", map[string]any{
			"tool": "vault_list", "outputChars": 120}),
		event(runner.EventToolCalled, at(0, 12), "s1", map[string]any{
			"tool": "vault_fill", "outputChars": 80}),
		event(runner.EventCredentialUsed, at(0, 13), "s1", map[string]any{
			"integration": "claims.example", "stepId": "s1"}),
		event(runner.EventToolCalled, at(0, 14), "s1", map[string]any{
			"tool": "web", "outputChars": 4_000}),
		event(runner.EventToolCalled, at(0, 15), "s1", map[string]any{
			"tool": "finish", "outputChars": 20}),

		event(runner.EventBrowserIntent, at(1, 0), "s1", map[string]any{
			"tool":   NavigateTool,
			"detail": NavigateTool + ` {"url":"https://claims.example/new?ref=1"}`}),

		event(runner.EventBrowserIntent, at(1, 1), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"j"}`}),
		event(runner.EventBrowserIntent, at(1, 2), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"a"}`}),
		event(runner.EventBrowserIntent, at(1, 3), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"n"}`}),
		event(runner.EventBrowserIntent, at(1, 4), "s1", map[string]any{
			"tool": "click", "detail": `click {"element":"the Next button"}`}),
		event(runner.EventBrowserIntent, at(1, 5), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"Enter"}`}),
		event(runner.EventBrowserIntent, at(1, 6), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"1"}`}),
		event(runner.EventStepFinished, at(5, 0), "s1", map[string]any{"status": "done"}),
		event(core.EventTaskClosed, at(10, 0), "", map[string]any{}),
	}
	return task, steps, events, usage
}

func TestTheRollupCountsWhatWasUsed(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := used()
	out := count(db, task, steps, events, usage)

	if out.Tools["vault_fill"] != 1 || out.Tools["vault_list"] != 1 ||
		out.Tools["web"] != 1 || out.Tools["finish"] != 1 || len(out.Tools) != 4 {
		t.Errorf("tools = %v", out.Tools)
	}
	if out.BrowserTools[NavigateTool] != 1 || out.BrowserTools["press"] != 5 ||
		out.BrowserTools["click"] != 1 || len(out.BrowserTools) != 3 {
		t.Errorf("browserTools = %v", out.BrowserTools)
	}
	if out.Credentials["claims.example"] != 1 || len(out.Credentials) != 1 {
		t.Errorf("credentials = %v", out.Credentials)
	}
	if out.CredentialKinds["claims.example"]["browser"] != 1 {
		t.Errorf("credentialKinds = %v", out.CredentialKinds)
	}

	if out.KeyPresses != 5 || out.SingleKeyPresses != 4 {
		t.Errorf("keys = %d, single = %d, want 5 and 4", out.KeyPresses, out.SingleKeyPresses)
	}

	if len(out.Spelled) != 1 {
		t.Fatalf("spelled = %+v", out.Spelled)
	}
	want := Spelled{StepID: "s1", Site: "claims.example", Text: "jan", Keys: 3}
	if out.Spelled[0] != want {
		t.Errorf("spelled = %+v, want %+v", out.Spelled[0], want)
	}
}

func TestASpellingSaysWhereItHappened(t *testing.T) {
	db := opened(t)
	task := store.Task{ID: "t68", Status: store.TaskClosed, CreatedAt: at(0, 0)}
	steps := []store.Step{
		{ID: "s1", TaskID: "t68", Kind: store.StepKind("browser"),
			Meta: map[string]any{metaProfile: "mail"}},
	}
	events := []store.Event{
		event(runner.EventBrowserIntent, at(1, 0), "s1", map[string]any{
			"tool": PressKeyTool, "detail": PressKeyTool + ` {"key":"h"}`}),
		event(runner.EventBrowserIntent, at(1, 1), "s1", map[string]any{
			"tool": PressKeyTool, "detail": PressKeyTool + ` {"key":"i"}`}),
	}
	out := count(db, task, steps, events, core.Usage{})
	if len(out.Spelled) != 1 || out.Spelled[0].Site != "mail" ||
		out.Spelled[0].Text != "hi" {
		t.Fatalf("spelled = %+v", out.Spelled)
	}

	if out.SingleKeyPresses != 2 || out.KeyPresses != 0 {
		t.Errorf("single = %d, keys = %d", out.SingleKeyPresses, out.KeyPresses)
	}

	plain := []store.Step{{ID: "s1", TaskID: "t68", Kind: store.StepKind("browser")}}
	broken := count(db, task, plain, []store.Event{
		event(runner.EventBrowserIntent, at(1, 0), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"a"}`}),
		event(runner.EventBrowserIntent, at(1, 1), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"b"}`}),
		event(runner.EventBrowserIntent, at(1, 2), "s1", map[string]any{
			"tool": NavigateTool, "detail": NavigateTool + ` {"url":"about:blank"}`}),
		event(runner.EventBrowserIntent, at(1, 3), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"c"}`}),
		event(runner.EventBrowserIntent, at(1, 4), "s1", map[string]any{
			"tool": "press", "detail": `press {"key":"d"}`}),
	}, core.Usage{})
	if len(broken.Spelled) != 2 {
		t.Fatalf("spelled = %+v", broken.Spelled)
	}
	if broken.Spelled[0].Text != "ab" || broken.Spelled[0].Site != "" {
		t.Errorf("the first run = %+v", broken.Spelled[0])
	}

	if broken.Spelled[1].Text != "cd" || broken.Spelled[1].Site != "" {
		t.Errorf("the run left open at the end = %+v", broken.Spelled[1])
	}
}

func TestTheTablesSayWhatWasUsed(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := used()
	out := count(db, task, steps, events, usage)

	tables := UsesTables([]Task{out})
	for _, want := range []string{"1 task", "5 key presses, 4 of them one character",
		"tools the model called", "vault_fill", "hands laid on a page", "press",
		"credentials read", "claims.example", "browser 1",
		"spelled one key at a time", "jan", "claims.example"} {
		if !strings.Contains(tables, want) {
			t.Errorf("the tables do not say %q:\n%s", want, tables)
		}
	}

	empty := UsesTables(nil)
	for _, want := range []string{"0 tasks", "nothing", "nothing was spelled"} {
		if !strings.Contains(empty, want) {
			t.Errorf("an empty window does not say %q:\n%s", want, empty)
		}
	}
}

func TestTheRollupCountsWhatTheHintsSaid(t *testing.T) {
	db := opened(t)
	task := store.Task{ID: "t70", Goal: "Book the room.", Status: store.TaskClosed,
		CreatedAt: at(0, 0)}
	steps := []store.Step{{ID: "s1", TaskID: "t70", Kind: store.StepKind("browser")}}
	events := []store.Event{
		event(runner.EventRecipeHinted, at(1, 0), "s1", map[string]any{
			"names": []string{"hostelworld_checkout_details"}, "route": "/pwa/checkout"}),
		event(runner.EventRecipeHinted, at(2, 0), "s1", map[string]any{
			"names": []string{"hostelworld_checkout_payment"}, "route": "/pwa/checkout"}),
	}
	out := count(db, task, steps, events, core.Usage{})
	if out.Recipes.Hinted != 2 {
		t.Fatalf("hinted = %d, wanted 2", out.Recipes.Hinted)
	}
	if !strings.Contains(Rollup(out), "recipes: hinted 2") {
		t.Errorf("the rollup does not say it:\n%s", Rollup(out))
	}
	if !strings.Contains(UsesTables([]Task{out}), "recipes: 2 hints handed to 1 task") {
		t.Errorf("the uses view does not say it:\n%s", UsesTables([]Task{out}))
	}

	off := count(db, task, steps, nil, core.Usage{})
	if strings.Contains(Rollup(off), "recipes:") {
		t.Errorf("a run with no hints has a recipes line:\n%s", Rollup(off))
	}
}

func TestTheLoginRefusalsAreCounted(t *testing.T) {
	task, steps, events, usage := scripted()
	events = append(events,
		event(runner.EventCredentialRefused, at(4, 0), "s2", map[string]any{
			"account": "testsite.errata.example", "host": "sunrise-deals.example",
			"stepId": "s2", "reason": runner.UntrustedHost,
		}),
		event(vaultlog.EventRefused, at(6, 0), "s2", map[string]any{
			"kind": "card", "field": "cvv", "stepId": "s2", "reason": "nothing on file",
		}),
	)
	out := count(opened(t), task, steps, events, usage)
	if out.Logins.Refused != 1 {
		t.Errorf("logins = %+v", out.Logins)
	}
	if out.VaultRequests.Refused != 1 {
		t.Errorf("vault requests = %+v", out.VaultRequests)
	}

	line := Rollup(out)
	if !strings.Contains(line, "logins 1 refused off their own site") {
		t.Errorf("the table does not say what the rule did:\n%s", line)
	}
}
