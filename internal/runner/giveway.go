package runner

import (
	"context"
	"errors"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/store"
)

const (
	WaitOpened    = "opened"
	WaitFailed    = "failed"
	WaitCancelled = "cancelled"
	WaitBusy      = "no_browser"
)

// firstWaiting returns the step first in line for the agent profile, or ""
// when no one waits.
func firstWaiting(provider browser.Provider) string {
	if waiting := browser.Waiting(provider, browser.AgentProfile); len(waiting) > 0 {
		return waiting[0]
	}
	return ""
}

// giveWay closes the warm browser while a worker waits for the agent profile,
// so the profile passes to the first in line.
func (r *Runner) giveWay(ctx context.Context, provider browser.Provider) {
	claimant := firstWaiting(provider)
	if claimant == "" || r.Store == nil {
		return
	}
	one, live := r.warmth.take(r.now())
	if one == nil {
		return
	}
	if !live {
		r.closeWarm(ctx, provider, one, ReasonWarmExpired)
		return
	}
	r.recordYield(ids(one.taskID, one.stepID), provider, one.sessionID, ReasonYielded,
		claimant, true)
	r.closeWarm(ctx, provider, one, ReasonYielded)
}

func (r *Runner) recordYield(eventIDs store.EventIDs, provider browser.Provider,
	sessionID, reason, to string, warm bool) {

	yielded := map[string]any{
		"browser": provider.ID(), "session": sessionID, "reason": reason,
	}
	if to != "" {
		yielded["to"] = to
	}
	if warm {
		yielded["warm"] = true
	}
	_ = r.Store.Append(EventBrowserYielded, eventIDs, yielded)
}

// recordWait writes one browser.waited for an open that queued for the
// profile, whether the open then succeeded, failed or was cancelled.
func (r *Runner) recordWait(eventIDs store.EventIDs, behind string, waited time.Duration,
	err error) {

	if waited <= 0 || r.Store == nil {
		return
	}
	payload := map[string]any{"for": behind, "ms": waited.Milliseconds(),
		"outcome": WaitOpened}
	if err != nil {
		payload["outcome"] = WaitFailed
		switch {
		case errors.Is(err, context.Canceled):
			payload["outcome"] = WaitCancelled
		case errors.Is(err, browser.ErrBusy):
			payload["outcome"] = WaitBusy
		}
		payload["error"] = err.Error()
	}
	_ = r.Store.Append(EventBrowserWaited, eventIDs, payload)
}

func (r *Runner) recordFailedWait(eventIDs store.EventIDs, err error) {
	var waited *browser.WaitError
	if errors.As(err, &waited) {
		r.recordWait(eventIDs, waited.For, waited.Waited, err)
	}
}
