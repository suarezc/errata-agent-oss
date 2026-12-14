package core

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func TestStateKeepsTheLastClosedTasksByClosedAtWithTheirAnswers(t *testing.T) {
	c := loop(t)
	was := store.Now
	defer func() { store.Now = was }()
	base := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)

	// Closing order differs from creation order, and two tasks close at the same instant.
	order := []int{7, 2, 12, 0, 9, 4, 11, 1, 5, 10, 3, 8, 6}
	ids := make([]string, len(order))
	for i := range order {
		task, err := c.Store.CreateTask(fmt.Sprintf("ask %d", i), store.Constraints{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Store.AddArtifact(store.ArtifactInput{
			TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer", Body: fmt.Sprintf("answer %d", i),
		}); err != nil {
			t.Fatal(err)
		}
		ids[i] = task.ID
	}
	for rank, i := range order {
		at := base.Add(time.Duration(rank) * time.Minute)
		if i == 6 {
			at = base.Add(time.Duration(rank-1) * time.Minute)
		}
		store.Now = func() time.Time { return at }
		if err := c.Store.SetTaskStatus(ids[i], store.TaskClosed); err != nil {
			t.Fatal(err)
		}
	}
	store.Now = was

	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state.Recent, everyClosedTask(t, c)) {
		t.Fatalf("recent = %+v\nwant %+v", state.Recent, everyClosedTask(t, c))
	}
	// Tasks 6 and 8 close at the same instant and stay in creation order.
	if len(state.Recent) != ClosedTasks || state.Recent[ClosedTasks-2].Answer != "answer 6" ||
		state.Recent[ClosedTasks-1].Answer != "answer 8" {
		t.Fatalf("recent = %+v", state.Recent)
	}
}

// everyClosedTask reads every closed task's answer, sorts by closed-at and keeps the last ClosedTasks.
func everyClosedTask(t *testing.T, c *Core) []ClosedTask {
	t.Helper()
	tasks, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	out := []ClosedTask{}
	for i := len(tasks) - 1; i >= 0; i-- {
		task, err := c.seen(tasks[i])
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != store.TaskOpen {
			out = append(out, c.closedTask(task))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ClosedAt < out[j].ClosedAt })
	if len(out) > ClosedTasks {
		out = out[len(out)-ClosedTasks:]
	}
	return out
}
