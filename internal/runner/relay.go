package runner

import (
	"context"
	"sync"

	"errata-agent/internal/store"
)

const EventWorkerSpawned = "worker.spawned"

const MetaSpawned = "spawned"

func Waits(step store.Step) bool {
	spawned, _ := step.Meta[MetaSpawned].(bool)
	return spawned
}

type Decision struct {
	Words string
}

type Relay struct {
	mu      sync.Mutex
	waiting map[string]chan Decision
}

func (r *Relay) Wait(key string) <-chan Decision {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.waiting == nil {
		r.waiting = map[string]chan Decision{}
	}

	ch := make(chan Decision, 1)
	r.waiting[key] = ch
	return ch
}

func (r *Relay) Give(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.waiting, key)
}

func (r *Relay) Deliver(key string, d Decision) bool {
	r.mu.Lock()
	ch, found := r.waiting[key]
	if found {
		delete(r.waiting, key)
	}
	r.mu.Unlock()
	if !found {
		return false
	}
	ch <- d
	return true
}

func (r *Relay) Waiting(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, found := r.waiting[key]
	return found
}

func (r *Runner) await(ctx context.Context, key string, announce func()) (Decision, bool) {
	ch := r.Relay.Wait(key)
	defer r.Relay.Give(key)
	if announce != nil {
		announce()
	}

	select {
	case d := <-ch:
		return d, true
	case <-ctx.Done():
		return Decision{}, false
	}
}
