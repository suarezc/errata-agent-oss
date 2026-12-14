package runner

import (
	"context"
	"errors"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const TabsTool = "browser_tabs"

const (
	tabsList   = "list"
	tabsClose  = "close"
	tabsSelect = "select"
)

func (b *browserTools) closeTab(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, bool) {
	if call.Name != schema.CloseTabTool {
		return toolOutput{}, nil, false
	}
	started := time.Now()
	b.said(EventBrowserIntent, map[string]any{
		"tool": call.Name, "detail": call.String(),
	})
	return b.pageAfter(ctx, call, b.closedTab(ctx), "", started), b.picture, true
}

func (b *browserTools) closedTab(ctx context.Context) string {
	open, err := b.openTabs(ctx)
	if err != nil {
		return PlainToolError(schema.CloseTabTool, err.Error())
	}
	if open.Count <= 1 {
		return "there is only one tab open, so there is nothing to go back to. Nothing " +
			"was closed."
	}
	if _, err := b.askTabs(ctx, map[string]any{"action": tabsClose}); err != nil {
		return PlainToolError(schema.CloseTabTool, err.Error())
	}

	previous := open.Index - 2
	if previous < 0 {
		previous = 0
	}
	if _, err := b.askTabs(ctx, map[string]any{"action": tabsSelect, "index": previous}); err != nil {
		return "the tab was closed, but going back to the one before it did not work: " +
			oneLine(err.Error())
	}
	return "closed the tab you were on"
}

func (b *browserTools) openTabs(ctx context.Context) (prompts.TabState, error) {
	listed, err := b.askTabs(ctx, map[string]any{"action": tabsList})
	if err != nil {
		return prompts.TabState{}, err
	}
	state, _ := prompts.ReadTabs(listed)
	return state, nil
}

func (b *browserTools) askTabs(ctx context.Context, args map[string]any) (string, error) {
	result, err := b.toolbox.Call(ctx, TabsTool, args)
	switch {
	case err != nil:
		return "", err
	case result.IsError:
		return "", errors.New(result.Text)
	}
	return result.Text, nil
}

const EventTabsCleared = "browser.tabs_closed"

const BlankPage = "about:blank"

func (r *Runner) startPage() string {
	if page := strings.TrimSpace(home.URL(r.Store)); page != "" {
		return page
	}
	return BlankPage
}

func (r *Runner) startTabs(ctx context.Context, toolbox browser.Toolbox, ids store.EventIDs,
	page string) {

	listed, err := toolbox.Call(ctx, TabsTool, map[string]any{"action": tabsList})
	if err != nil || listed.IsError {
		return
	}
	open, _ := prompts.ReadTabs(listed.Text)
	closed := 0

	for index := open.Count - 1; index >= 1; index-- {
		result, err := toolbox.Call(ctx, TabsTool,
			map[string]any{"action": tabsClose, "index": index})
		if err != nil || result.IsError {
			continue
		}
		closed++
	}
	if closed > 0 {
		if _, err := toolbox.Call(ctx, TabsTool,
			map[string]any{"action": tabsSelect, "index": 0}); err != nil {
			return
		}
	}

	if _, err := toolbox.Call(ctx, "browser_navigate",
		map[string]any{"url": page}); err != nil {
		return
	}
	if closed > 0 {
		_ = r.Store.Append(EventTabsCleared, ids, map[string]any{"n": closed})
	}
}
