package runner

import (
	"context"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/store"
)

const (
	MetaSession = "kernelSession"

	MetaCDP = "cdpUrl"

	MetaLiveView = "liveView"

	MetaKeptUntil = "keptUntil"

	MetaClosedReason = "browserClosed"
)

const (
	ReasonFinished  = "step_finished"
	ReasonCancelled = "cancelled"
	ReasonClosed    = "task_closed"
	ReasonExpired   = "expired"
	ReasonGone      = "session_expired"

	ReasonRetired = "retired"

	ReasonYielded = "yielded"

	ReasonDismissed = "dismissed"

	ReasonShutdown = "server_stopping"
)

const (
	KeptForOwner = "waiting_on_owner"

	KeptParked = "parked"
)

func SessionIDOf(session browser.Session) string {
	if named, ok := session.(interface{ SessionID() string }); ok {
		return named.SessionID()
	}
	return ""
}

type KeptSession struct {
	SessionID string
	CDPURL    string
	LiveView  string
	Until     time.Time
}

func Kept(step store.Step) (KeptSession, bool) {
	sessionID, _ := step.Meta[MetaSession].(string)
	until, _ := step.Meta[MetaKeptUntil].(string)
	if sessionID == "" || until == "" {
		return KeptSession{}, false
	}
	kept := KeptSession{SessionID: sessionID}
	kept.CDPURL, _ = step.Meta[MetaCDP].(string)
	kept.LiveView, _ = step.Meta[MetaLiveView].(string)
	if parsed, err := time.Parse(time.RFC3339, until); err == nil {
		kept.Until = parsed
	}
	return kept, true
}

func (r *Runner) keepSession(ctx context.Context, provider browser.Provider,
	step store.Step, session browser.Session, eventIDs store.EventIDs, reason string) {

	sessionID := SessionIDOf(session)
	if sessionID == "" {

		r.closeSession(ctx, provider, step, session, eventIDs, ReasonFinished)
		return
	}
	until := time.Now().Add(browser.KeepWindow()).UTC()
	_ = r.stepMetaWithEvent(step.ID, map[string]any{
		MetaSession:   sessionID,
		MetaCDP:       session.CDPURL(),
		MetaLiveView:  session.LiveViewURL(),
		MetaKeptUntil: until.Format(time.RFC3339),
	}, EventBrowserKept, eventIDs, map[string]any{
		"browser": provider.ID(), "session": sessionID, "reason": reason,
		"liveView": session.LiveViewURL(), "keptUntil": until.Format(time.RFC3339),
	})
}

func (r *Runner) closeSession(ctx context.Context, provider browser.Provider,
	step store.Step, session browser.Session, eventIDs store.EventIDs, reason string) {

	r.pages.drop(step.ID)
	r.holds.drop(step.ID)
	closeErr := ""
	if err := session.Close(ctx); err != nil {
		closeErr = err.Error()
	}
	closed := map[string]any{
		"browser": provider.ID(), "session": SessionIDOf(session),
		"reason": reason, "error": closeErr,
	}
	if info, copied := browser.CopyOf(session); copied {
		closed["copy"], closed["bytes"] = true, info.Bytes
	}
	_ = r.stepMetaWithEvent(step.ID, map[string]any{
		MetaKeptUntil: "", MetaClosedReason: reason, MetaBrowserKind: "",
	}, EventBrowserClosed, eventIDs, closed)
}

func (r *Runner) reattach(ctx context.Context, provider browser.Provider,
	step store.Step, eventIDs store.EventIDs) (browser.Session, bool) {

	kept, holding := Kept(step)
	if !holding {
		return nil, false
	}
	session, err := provider.Reattach(ctx, kept.SessionID)
	if err != nil {
		r.holds.drop(step.ID)
		_ = r.stepMetaWithEvent(step.ID, map[string]any{
			MetaKeptUntil: "", MetaClosedReason: ReasonGone, MetaBrowserKind: "",
		}, EventBrowserClosed, eventIDs, map[string]any{
			"browser": provider.ID(), "session": kept.SessionID,
			"reason": ReasonGone, "error": err.Error(),
		})
		return nil, false
	}
	_ = r.Store.Append(EventBrowserReattached, eventIDs, map[string]any{
		"browser": provider.ID(), "session": kept.SessionID,
		"liveView": session.LiveViewURL(),
	})
	return session, true
}

func (r *Runner) CloseKept(ctx context.Context, step store.Step, reason string) {
	kept, holding := Kept(step)
	if !holding {
		return
	}
	provider := r.browserProvider()
	eventIDs := ids(step.TaskID, step.ID)
	session, err := provider.Reattach(ctx, kept.SessionID)
	if err != nil {
		r.holds.drop(step.ID)
		_ = r.stepMetaWithEvent(step.ID, map[string]any{
			MetaKeptUntil: "", MetaClosedReason: reason, MetaBrowserKind: "",
		}, EventBrowserClosed, eventIDs, map[string]any{
			"browser": provider.ID(), "session": kept.SessionID,
			"reason": reason, "error": err.Error(), "alreadyGone": true,
		})
		return
	}
	r.closeSession(ctx, provider, step, session, eventIDs, reason)
}

func (r *Runner) CloseKeptForTask(ctx context.Context, taskID, reason string) int {
	steps, err := r.Store.ListSteps(taskID)
	if err != nil {
		return 0
	}
	closed := 0
	for _, step := range steps {
		if _, holding := Kept(step); !holding {
			continue
		}
		r.CloseKept(ctx, step, reason)
		closed++
	}
	return closed
}

func (r *Runner) ReapKept(ctx context.Context, now time.Time) int {
	steps, err := r.Store.KeptSteps()
	if err != nil {
		return 0
	}
	reaped := 0
	for _, step := range steps {
		kept, holding := Kept(step)
		if !holding {
			continue
		}

		if step.Status == store.StepClaimed {
			continue
		}

		if step.Status == store.StepParked {
			continue
		}

		if !kept.Until.IsZero() && kept.Until.After(now) {
			continue
		}
		r.CloseKept(ctx, step, ReasonExpired)
		reaped++
	}
	return reaped
}

func (r *Runner) ReapEvery(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = DefaultReapInterval
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			r.ReapKept(ctx, now.UTC())
			r.ReapWarm(ctx, now.UTC())
			r.giveWay(ctx, r.browserProvider())
		}
	}
}

const DefaultReapInterval = time.Minute

func holding(step store.Step) bool {
	for _, key := range []string{"kernelSession", "cdpUrl"} {
		if value, _ := step.Meta[key].(string); strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func (r *Runner) stepMetaWithEvent(stepID string, meta map[string]any, eventType string,
	eventIDs store.EventIDs, payload map[string]any) error {

	return r.Store.Tx(func(tx *store.Store) error {
		if err := tx.SetStepMeta(stepID, meta); err != nil {
			return err
		}
		return tx.Append(eventType, eventIDs, payload)
	})
}
