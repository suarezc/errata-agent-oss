package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Queue is a provider whose profiles are held by one session at a time.
type Queue interface {
	// Waiting returns who is waiting for the profile, first in line first.
	Waiting(profile string) []string
}

// Waiting returns who is waiting for the profile on a provider that queues,
// and nil on one that does not.
func Waiting(provider Provider, profile string) []string {
	if queue, ok := provider.(Queue); ok {
		return queue.Waiting(profile)
	}
	return nil
}

type claim struct {
	who    string
	queued func()

	immediate bool

	bound time.Duration
}

type claimKey struct{}

// Claiming names who opens a browser under ctx, so the queue lists them by
// that name. The queue calls queued, on its own goroutine, when the open has
// to wait.
func Claiming(ctx context.Context, who string, queued func()) context.Context {
	return context.WithValue(ctx, claimKey{}, claim{who: who, queued: queued})
}

// Bounded is Claiming with a limit on the wait: an open still waiting for the
// profile after bound returns an error that wraps ErrBusy.
func Bounded(ctx context.Context, who string, bound time.Duration, queued func()) context.Context {
	return context.WithValue(ctx, claimKey{}, claim{who: who, queued: queued, bound: bound})
}

// Immediate names who opens a browser under ctx, and makes an open that would
// wait for the profile return an error that wraps ErrBusy instead.
func Immediate(ctx context.Context, who string) context.Context {
	return context.WithValue(ctx, claimKey{}, claim{who: who, immediate: true})
}

// ErrBusy is an open that did not get the profile because another session
// held it or waited for it.
var ErrBusy = errors.New("the browser profile is held")

func claimOf(ctx context.Context) claim {
	held, _ := ctx.Value(claimKey{}).(claim)
	return held
}

// WaitError is an open that failed after it waited for the profile.
type WaitError struct {
	For    string
	Waited time.Duration
	Err    error
}

func (e *WaitError) Error() string { return e.Err.Error() }

func (e *WaitError) Unwrap() error { return e.Err }

func waitError(behind string, waited time.Duration, err error) error {
	if waited <= 0 {
		return err
	}
	return &WaitError{For: behind, Waited: waited, Err: err}
}

type waiter struct {
	id    string
	who   string
	ready chan struct{}
}

// profileQueue hands a profile to one session at a time, in the order the
// sessions asked for it.
type profileQueue struct {
	mu      sync.Mutex
	holder  string
	waiting []*waiter
}

func newProfileQueue() *profileQueue { return &profileQueue{} }

func (q *profileQueue) take(ctx context.Context, id string) (string, time.Duration, error) {
	q.mu.Lock()
	if q.holder == "" && len(q.waiting) == 0 {
		q.holder = id
		q.mu.Unlock()
		return "", 0, nil
	}
	claimed := claimOf(ctx)
	if claimed.immediate {
		behind := q.holder
		q.mu.Unlock()
		return behind, 0, fmt.Errorf("session %s holds it: %w", behind, ErrBusy)
	}
	who := claimed.who
	if who == "" {
		who = id
	}
	in := &waiter{id: id, who: who, ready: make(chan struct{})}
	q.waiting = append(q.waiting, in)
	behind := q.holder
	q.mu.Unlock()
	started := time.Now()
	if claimed.queued != nil {
		go claimed.queued()
	}
	var bound <-chan time.Time
	if claimed.bound > 0 {
		timer := time.NewTimer(claimed.bound)
		defer timer.Stop()
		bound = timer.C
	}
	why := error(nil)
	select {
	case <-in.ready:
		return behind, time.Since(started), nil
	case <-ctx.Done():
		why = ctx.Err()
	case <-bound:
		why = ErrBusy
	}
	waited := time.Since(started)
	if !q.leave(in) {
		q.give(id)
	}
	if why == ErrBusy {
		return behind, waited, fmt.Errorf("the browser profile is still open in "+
			"session %s after %s: %w", behind, waited.Round(time.Millisecond), why)
	}
	return behind, waited, fmt.Errorf(
		"the browser profile is still open in session %s after %s, and this "+
			"step ran out of time waiting for it: %w",
		behind, waited.Round(time.Millisecond), why)
}

// leave takes a waiter out of the line, and returns false when the profile
// was already handed to it.
func (q *profileQueue) leave(out *waiter) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, in := range q.waiting {
		if in == out {
			q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
			return true
		}
	}
	return false
}

func (q *profileQueue) give(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.holder != id {
		return
	}
	q.holder = ""
	if len(q.waiting) == 0 {
		return
	}
	next := q.waiting[0]
	q.waiting = q.waiting[1:]
	q.holder = next.id
	close(next.ready)
}

func (q *profileQueue) queued() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]string, 0, len(q.waiting))
	for _, in := range q.waiting {
		out = append(out, in.who)
	}
	return out
}
