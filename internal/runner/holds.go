package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

const (
	EnvBrowserWait = "ERRATA_AGENT_BROWSER_WAIT_SECONDS"

	DefaultBrowserWait = 30 * time.Second

	// MostBrowserWait is the longest an open waits for a browser before the
	// worker is parked without one.
	MostBrowserWait = 60 * time.Second
)

// BrowserWait is how long an open waits for the writable browser.
func BrowserWait() time.Duration {
	raw := strings.TrimSpace(os.Getenv(EnvBrowserWait))
	if raw == "" {
		return DefaultBrowserWait
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return DefaultBrowserWait
	}
	return min(time.Duration(n)*time.Second, MostBrowserWait)
}

func (r *Runner) browserWait() time.Duration {
	if r.BrowserWait > 0 {
		return min(r.BrowserWait, MostBrowserWait)
	}
	return BrowserWait()
}

const (
	EventBrowserWaiting = "browser.waiting"

	EventBrowserNone = "browser.none"
)

const (
	MetaBrowserWait = store.MetaBrowserWait

	MetaBrowserWaitSince = store.MetaBrowserWaitSince

	MetaBrowserHeldBy = store.MetaBrowserHeldBy

	MetaBrowserMisses = store.MetaBrowserMisses

	// MetaBrowserWanted is the browser_open arguments a steer opens again.
	MetaBrowserWanted = "browserWanted"

	BrowserWaiting = store.BrowserWaiting

	BrowserNone = store.BrowserNone
)

type browserHold struct {
	step  string
	kind  string
	since time.Time
}

// browserHolds is which steps of this process hold a browser, and since when.
type browserHolds struct {
	mu sync.Mutex
	by map[string]browserHold
}

func (h *browserHolds) put(stepID, kind string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by == nil {
		h.by = map[string]browserHold{}
	}
	if was, held := h.by[stepID]; held && was.kind == kind {
		return
	}
	h.by[stepID] = browserHold{step: stepID, kind: kind, since: now}
}

func (h *browserHolds) drop(stepID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.by, stepID)
}

func (h *browserHolds) list(except string) []browserHold {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]browserHold, 0, len(h.by))
	for _, hold := range h.by {
		if hold.step != except {
			out = append(out, hold)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].since.Before(out[j].since) })
	return out
}

// holders is the browsers other steps hold, as the record and the model read
// them.
func (r *Runner) holders(except string) ([]map[string]any, []prompts.BrowserHolder) {
	held := r.holds.list(except)
	recorded := make([]map[string]any, 0, len(held))
	shown := make([]prompts.BrowserHolder, 0, len(held))
	for _, hold := range held {
		title := ""
		if r.Store != nil {
			if step, err := r.Store.GetStep(hold.step); err == nil {
				title = step.Title
			}
		}
		recorded = append(recorded, map[string]any{
			"step": hold.step, "kind": hold.kind, "since": hold.since.UTC().Format(time.RFC3339),
		})
		shown = append(shown, prompts.BrowserHolder{
			Step: hold.step, Title: title, Copy: hold.kind == BrowserReadCopy,
			Since: prompts.InZone(hold.since, r.timezone()).Format(prompts.MomentFormat),
		})
	}
	return recorded, shown
}

// waitWatch writes browser.waiting and lists the step as waiting when an open
// starts to wait, and takes the listing off when the open returns.
type waitWatch struct {
	r        *Runner
	step     store.Step
	eventIDs store.EventIDs
	bound    time.Duration

	mu      sync.Mutex
	over    bool
	started bool
}

func (w *waitWatch) began() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.over || w.r.Store == nil {
		return
	}
	w.started = true
	recorded, _ := w.r.holders(w.step.ID)
	since := w.r.now().UTC().Format(time.RFC3339)
	_ = w.r.stepMetaWithEvent(w.step.ID, map[string]any{
		MetaBrowserWait: BrowserWaiting, MetaBrowserWaitSince: since,
		MetaBrowserHeldBy: recorded,
	}, EventBrowserWaiting, w.eventIDs, map[string]any{
		"heldBy": recorded, "boundMs": w.bound.Milliseconds(),
	})
}

func (w *waitWatch) ended() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.over = true
	if w.started && w.r.Store != nil {
		_ = w.r.Store.SetStepMeta(w.step.ID, map[string]any{
			MetaBrowserWait: "", MetaBrowserWaitSince: "", MetaBrowserHeldBy: nil,
		})
	}
}

// noBrowser lists the step as parked for want of a browser, writes
// browser.none, and returns the result of the open and the worker's report.
func (r *Runner) noBrowser(step store.Step, eventIDs store.EventIDs, waited time.Duration) (string, string) {
	recorded, shown := r.holders(step.ID)
	misses := 1
	if fresh, err := r.Store.GetStep(step.ID); err == nil {
		misses = store.MetaInt(fresh.Meta[MetaBrowserMisses]) + 1
	}
	_ = r.stepMetaWithEvent(step.ID, map[string]any{
		MetaBrowserWait: BrowserNone, MetaBrowserWaitSince: r.now().UTC().Format(time.RFC3339),
		MetaBrowserHeldBy: recorded, MetaBrowserMisses: misses,
	}, EventBrowserNone, eventIDs, map[string]any{
		"heldBy": recorded, "misses": misses, "waitedMs": waited.Milliseconds(),
	})
	return prompts.NoBrowserOpened(waited, shown),
		prompts.WorkerNoBrowser(step.ID, waited, misses, shown)
}

func busy(err error) bool { return errors.Is(err, browser.ErrBusy) }

// RuleNoBrowser is the failure of an open that waited its bound and got no
// browser. The worker is parked, not failed.
const RuleNoBrowser = "no_browser_free"

type waitlessKey struct{}

// withoutWait makes an open under ctx take a browser only if one is free now.
func withoutWait(ctx context.Context) context.Context {
	return context.WithValue(ctx, waitlessKey{}, true)
}

func waitless(ctx context.Context) bool {
	is, _ := ctx.Value(waitlessKey{}).(bool)
	return is
}

func browserKindOf(session browser.Session) string {
	if browser.IsCopy(session) {
		return BrowserReadCopy
	}
	return BrowserWritable
}

// BrowserMisses is how many times a browser open has found no browser free for
// the step.
func BrowserMisses(step store.Step) int { return store.MetaInt(step.Meta[MetaBrowserMisses]) }

// Wanted is the browser_open arguments of a worker parked because no browser
// came free, and false for any other step.
func Wanted(step store.Step) (json.RawMessage, bool) {
	if wait, _ := step.Meta[MetaBrowserWait].(string); wait != BrowserNone {
		return nil, false
	}
	wanted, _ := step.Meta[MetaBrowserWanted].(string)
	if strings.TrimSpace(wanted) == "" {
		return nil, false
	}
	return json.RawMessage(wanted), true
}
