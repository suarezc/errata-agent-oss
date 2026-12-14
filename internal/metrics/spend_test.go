package metrics

import (
	"testing"
	"time"

	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func filed(t *testing.T, db *store.Store, role, name string, input, cached, output int) {
	t.Helper()
	if err := db.Append(runner.EventRequestCompleted, store.EventIDs{}, map[string]any{
		"role": role, "model": name, "durationMs": 1_000,
		"inputTokens": input, "cachedTokens": cached, "outputTokens": output,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSpendIsRolledUpByDayAndSeat(t *testing.T) {
	db := opened(t)
	filed(t, db, "agent", "gpt-5.6-sol", 100_000, 90_000, 1_000)
	filed(t, db, "agent", "gpt-5.6-sol", 50_000, 40_000, 500)
	filed(t, db, "worker", "gpt-5.6-terra", 200_000, 0, 2_000)

	spend, err := SpendOf(db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(spend.Days) != 1 {
		t.Fatalf("days = %d, want 1: %+v", len(spend.Days), spend.Days)
	}
	if spend.Days[0].Day != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("day = %q", spend.Days[0].Day)
	}
	agent := spend.Roles["agent"]
	if agent.Calls != 2 || agent.InputTokens != 150_000 ||
		agent.CachedTokens != 130_000 || agent.OutputTokens != 1_500 {
		t.Errorf("agent = %+v", agent)
	}

	wantAgent := (20_000*4.0 + 130_000*0.40 + 1_500*20) / 1e6
	if agent.CostUSD < wantAgent-1e-9 || agent.CostUSD > wantAgent+1e-9 {
		t.Errorf("agent cost = %f, want %f", agent.CostUSD, wantAgent)
	}

	worker := spend.Roles["worker"]
	wantWorker := (200_000*2.0 + 2_000*12) / 1e6
	if worker.CostUSD < wantWorker-1e-9 || worker.CostUSD > wantWorker+1e-9 {
		t.Errorf("worker cost = %f, want %f", worker.CostUSD, wantWorker)
	}
	if spend.Total.Calls != 3 || spend.Total.InputTokens != 350_000 {
		t.Errorf("total = %+v", spend.Total)
	}
	if spend.Days[0].Roles["worker"].OutputTokens != 2_000 {
		t.Errorf("the day does not carry the worker: %+v", spend.Days[0])
	}
}

func TestSpendOutsideTheWindowIsNotCounted(t *testing.T) {
	db := opened(t)
	filed(t, db, "agent", "gpt-5.6-sol", 100_000, 0, 1_000)

	spend, err := SpendOf(db, Options{Since: time.Now().UTC().Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(spend.Days) != 0 || spend.Total.Calls != 0 {
		t.Errorf("spend = %+v", spend)
	}
}

func TestATasksSpendIsSplitBySeat(t *testing.T) {
	db := opened(t)
	task, steps, events, usage := scripted()
	out := count(db, task, steps, events, usage)

	if out.SpendByRole["worker"].Calls != 2 {
		t.Errorf("spendByRole = %+v", out.SpendByRole)
	}
	if out.SpendByRole["worker"].InputTokens != 30_000 ||
		out.SpendByRole["worker"].OutputTokens != 600 {
		t.Errorf("worker = %+v", out.SpendByRole["worker"])
	}
	want := (10_000*4.0 + 20_000*0.40 + 600*20) / 1e6
	if got := out.SpendByRole["worker"].CostUSD; got < want-1e-9 || got > want+1e-9 {
		t.Errorf("worker cost = %f, want %f", got, want)
	}
}
