package runner

import (
	"context"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/store"
)

func Moment(task store.Task, step store.Step) (time.Time, bool) {
	if step.Moment != nil && strings.TrimSpace(*step.Moment) != "" {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(*step.Moment)); err == nil {
			return at, true
		}
	}
	if task.NotBefore == nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, *task.NotBefore)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) timezone() string {
	owner, err := r.Store.GetOwner()
	if err != nil {
		return ""
	}
	return owner.Timezone
}

func readPage(ctx context.Context, provider browser.Provider,
	session browser.Session) (snapshot, failure string) {

	toolbox, err := provider.Tools(ctx, session)
	if err != nil {
		return "", "the browser driver would not start: " + err.Error()
	}
	defer toolbox.Close()
	page, err := readSnapshot(ctx, toolbox)
	if err != nil {
		return "", "the page could not be read: " + err.Error()
	}
	return page, ""
}
