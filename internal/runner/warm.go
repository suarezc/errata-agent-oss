package runner

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/store"
)

const EventBrowserWarmed = "browser.warmed"

const (
	ReasonWarmExpired = "warm_expired"

	ReasonWarmSuperseded = "warm_superseded"

	ReasonWarm = "warm"
)

const EnvWarmSeconds = "ERRATA_AGENT_BROWSER_WARM_SECONDS"

const DefaultWarmSeconds = 600

func WarmSeconds() int {
	raw := strings.TrimSpace(os.Getenv(EnvWarmSeconds))
	if raw == "" {
		return DefaultWarmSeconds
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return DefaultWarmSeconds
	}
	return n
}

func WarmWindow() time.Duration { return time.Duration(WarmSeconds()) * time.Second }

type warmBrowser struct {
	sessionID string
	taskID    string
	stepID    string

	bootMs int64
	until  time.Time
}

type warmHold struct {
	mu   sync.Mutex
	warm *warmBrowser
}

func (h *warmHold) put(one *warmBrowser) (*warmBrowser, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.warm
	h.warm = one
	return was, was != nil
}

func (h *warmHold) take(now time.Time) (*warmBrowser, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	one := h.warm
	if one == nil {
		return nil, false
	}
	h.warm = nil
	if !one.until.After(now) {

		return one, false
	}
	return one, true
}

func (r *Runner) keepWarm(ctx context.Context, provider browser.Provider, step store.Step,
	session browser.Session, eventIDs store.EventIDs, bootMs int64) bool {

	window := WarmWindow()
	sessionID := SessionIDOf(session)
	if window <= 0 || sessionID == "" || r.Store == nil {
		return false
	}
	until := r.now().Add(window).UTC()
	was, replaced := r.warmth.put(&warmBrowser{
		sessionID: sessionID, taskID: step.TaskID, stepID: step.ID,
		bootMs: bootMs, until: until,
	})
	if replaced {

		r.closeWarm(ctx, provider, was, ReasonWarmSuperseded)
	}
	r.holds.drop(step.ID)
	_ = r.stepMetaWithEvent(step.ID, map[string]any{
		MetaKeptUntil: "", MetaClosedReason: ReasonWarm, MetaBrowserKind: "",
	}, EventBrowserWarmed, eventIDs, map[string]any{
		"browser": provider.ID(), "session": sessionID, "profile": browser.AgentProfile,
		"bootMs": bootMs, "warmUntil": until.Format(time.RFC3339),
	})
	r.giveWay(ctx, provider)
	return true
}

func (r *Runner) YieldKept(ctx context.Context, step store.Step, reason, to string) bool {
	kept, holding := Kept(step)
	if !holding {
		return false
	}
	provider := r.browserProvider()
	eventIDs := ids(step.TaskID, step.ID)
	yielded := map[string]any{
		"browser": provider.ID(), "session": kept.SessionID, "reason": reason,
	}
	if to != "" {
		yielded["to"] = to
	}
	_ = r.Store.Append(EventBrowserYielded, eventIDs, yielded)
	r.pages.drop(step.ID)
	r.holds.drop(step.ID)
	window := WarmWindow()
	if window <= 0 || kept.SessionID == "" || r.Store == nil ||
		browserKind(step) == BrowserReadCopy {

		r.CloseKept(ctx, step, reason)
		return true
	}

	_ = r.Store.SetStepMeta(step.ID, map[string]any{
		MetaKeptUntil: "", MetaClosedReason: reason, MetaBrowserKind: "",
	})
	until := r.now().Add(window).UTC()
	was, replaced := r.warmth.put(&warmBrowser{
		sessionID: kept.SessionID, taskID: step.TaskID, stepID: step.ID, until: until,
	})
	if replaced {
		r.closeWarm(ctx, provider, was, ReasonWarmSuperseded)
	}
	_ = r.Store.Append(EventBrowserWarmed, eventIDs, map[string]any{
		"browser": provider.ID(), "session": kept.SessionID,
		"profile": browser.AgentProfile, "warmUntil": until.Format(time.RFC3339),
		"yielded": true,
	})
	r.giveWay(ctx, provider)
	return true
}

// takeWarm gives the warm browser to a worker already waiting for the profile
// before it would give it to this newcomer.
func (r *Runner) takeWarm(ctx context.Context, provider browser.Provider,
	eventIDs store.EventIDs) (browser.Session, int64, bool) {

	if firstWaiting(provider) != "" {
		r.giveWay(ctx, provider)
		return nil, 0, false
	}
	one, live := r.warmth.take(r.now())
	if one == nil {
		return nil, 0, false
	}
	if !live {
		r.closeWarm(ctx, provider, one, ReasonWarmExpired)
		return nil, 0, false
	}
	session, err := provider.Reattach(ctx, one.sessionID)
	if err != nil {
		r.warmGone(one, provider, err.Error())
		return nil, 0, false
	}
	_ = r.Store.Append(EventBrowserReattached, eventIDs, map[string]any{
		"browser": provider.ID(), "session": one.sessionID,
		"liveView": session.LiveViewURL(), "warm": true,
	})
	return session, one.bootMs, true
}

func (r *Runner) makeWay(ctx context.Context, provider browser.Provider) {
	if one, _ := r.warmth.take(r.now()); one != nil {
		r.closeWarm(ctx, provider, one, ReasonWarmSuperseded)
	}
}

func (r *Runner) ReapWarm(ctx context.Context, now time.Time) int {
	r.warmth.mu.Lock()
	one := r.warmth.warm
	if one == nil || one.until.After(now) {
		r.warmth.mu.Unlock()
		return 0
	}
	r.warmth.warm = nil
	r.warmth.mu.Unlock()
	r.closeWarm(ctx, r.browserProvider(), one, ReasonWarmExpired)
	return 1
}

func (r *Runner) CloseWarm(ctx context.Context) int {
	if r == nil {
		return 0
	}
	one, _ := r.warmth.take(r.now())
	if one == nil {
		return 0
	}
	r.closeWarm(ctx, r.browserProvider(), one, ReasonShutdown)
	return 1
}

func (r *Runner) closeWarm(ctx context.Context, provider browser.Provider,
	one *warmBrowser, reason string) {

	if one == nil {
		return
	}
	session, err := provider.Reattach(ctx, one.sessionID)
	if err != nil {
		r.warmGone(one, provider, err.Error())
		return
	}
	closeErr := ""
	if err := session.Close(ctx); err != nil {
		closeErr = err.Error()
	}
	_ = r.Store.Append(EventBrowserClosed, ids(one.taskID, one.stepID), map[string]any{
		"browser": provider.ID(), "session": one.sessionID, "reason": reason,
		"warm": true, "error": closeErr,
	})
}

func (r *Runner) warmGone(one *warmBrowser, provider browser.Provider, why string) {
	if r.Store == nil {
		return
	}
	_ = r.Store.Append(EventBrowserClosed, ids(one.taskID, one.stepID), map[string]any{
		"browser": provider.ID(), "session": one.sessionID, "reason": ReasonGone,
		"warm": true, "error": why, "alreadyGone": true,
	})
}
