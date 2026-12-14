package browser

import (
	"context"
	"errors"
	"testing"
	"time"
)

func queuedAs(t *testing.T, q *profileQueue, ctx context.Context, id string) chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, _, err := q.take(Claiming(ctx, "step-"+id, nil), id)
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, who := range q.queued() {
			if who == "step-"+id {
				return done
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never queued", id)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTheProfileGoesToWhoeverAskedFirst(t *testing.T) {
	q := newProfileQueue()
	if _, _, err := q.take(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	b := queuedAs(t, q, t.Context(), "b")
	c := queuedAs(t, q, t.Context(), "c")
	if got := q.queued(); len(got) != 2 || got[0] != "step-b" || got[1] != "step-c" {
		t.Fatalf("queued = %v", got)
	}

	q.give("a")
	if err := <-b; err != nil {
		t.Fatal(err)
	}
	select {
	case <-c:
		t.Fatal("c took the profile while b held it")
	case <-time.After(20 * time.Millisecond):
	}
	q.give("b")
	if err := <-c; err != nil {
		t.Fatal(err)
	}
}

func TestAWaiterThatGivesUpLeavesTheLine(t *testing.T) {
	q := newProfileQueue()
	if _, _, err := q.take(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	b := queuedAs(t, q, ctx, "b")
	c := queuedAs(t, q, t.Context(), "c")
	cancel()
	if err := <-b; !errors.Is(err, context.Canceled) {
		t.Fatalf("b's take = %v", err)
	}
	if got := q.queued(); len(got) != 1 || got[0] != "step-c" {
		t.Fatalf("queued = %v after b gave up", got)
	}
	q.give("a")
	if err := <-c; err != nil {
		t.Fatal(err)
	}
}

func TestAFailedOpenAfterAWaitSaysHowLongItWaited(t *testing.T) {
	fake := &Fake{OneAtATime: true}
	holder, err := fake.Open(t.Context(), AgentProfile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err = fake.Open(ctx, AgentProfile)
	var waited *WaitError
	if !errors.As(err, &waited) {
		t.Fatalf("open = %v, want a WaitError", err)
	}
	if waited.For != holder.(*FakeSession).SessionID() || waited.Waited <= 0 {
		t.Errorf("wait = %+v", waited)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("open = %v, want it to wrap the deadline", err)
	}
}
