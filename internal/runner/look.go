package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
)

func (b *browserTools) look(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, bool) {
	if call.Name != schema.LookTool {
		return toolOutput{}, nil, false
	}
	asked := lookArgs(call)
	switch {
	case asked.Find != "":

		out, handled := b.found(ctx, call, asked.Find)
		return out, nil, handled
	case asked.names():

		return b.locator(ctx, call)
	}
	r := b.runner
	started := time.Now()
	b.said(EventBrowserIntent, map[string]any{
		"tool": call.Name, "detail": call.String(),
	})

	out := prompts.LookOutput{Tabs: prompts.TabLine(b.tabs, b.tabs)}
	shot, saved, page := "", shotArtifacts{}, []byte(nil)
	png, err := b.session.Screenshot(ctx)
	switch {
	case err != nil:
		out.Failed = err.Error()
	default:
		b.shots++
		page = b.pageShot(ctx)
		path, written, storeErr := r.recordShot(b.task, b.step, b.shots, png,
			page, "look (the worker asked for the screen)", ViewWindow, b.trail)
		if storeErr != nil {
			out.Failed = storeErr.Error()
		} else {
			shot, saved = path, written
			out.ScreenshotID, out.PageID = saved.Window.ID, saved.Page.ID
		}
	}

	if probe, probeErr := readProbe(ctx, b.toolbox, dialogCode()); probeErr != nil {
		out.Err = probeErr.Error()
	} else {
		out.Dialog, out.URL, out.Title = probe.Dialog, probe.URL, probe.Title
	}

	output := prompts.LookAnswer(out)
	b.caller.Action(call.Name, argumentsOf(call), output, "", shot, time.Since(started))
	b.said(EventBrowserResult, map[string]any{
		"tool": call.Name, "detail": call.String(), "outcome": oneLine(output),
		"durationMs": time.Since(started).Milliseconds(),
	})
	if saved.Window.ID == "" {
		return toolOutput{Output: output}, nil, true
	}

	whole := asked.WholePage && saved.Page.ID != ""
	note := prompts.LookImageNote(saved.Window.ID, saved.Page.ID, whole)
	handed, handedID := png, saved.Window.ID
	if whole {
		handed, handedID = page, saved.Page.ID
	}
	r.shown(b.task, b.step, handedID, "")
	picture := model.ImageItem(
		prompts.ScreenNote(prompts.InZone(r.now(), r.timezone()), note),
		base64.StdEncoding.EncodeToString(handed), ShotMIME, shot)
	return toolOutput{Output: output}, []model.Item{picture}, true
}

type lookAsked struct {
	Find      string `json:"find"`
	Role      string `json:"role"`
	Name      string `json:"name"`
	At        string `json:"at"`
	WholePage bool   `json:"whole_page"`
}

func (a lookAsked) names() bool { return a.Name != "" || a.At != "" }

func lookArgs(call model.FunctionCall) lookAsked {
	var in lookAsked
	if json.Unmarshal(call.Arguments, &in) != nil {
		return lookAsked{}
	}
	in.Find, in.Role = strings.TrimSpace(in.Find), strings.TrimSpace(in.Role)
	in.Name, in.At = strings.TrimSpace(in.Name), strings.TrimSpace(in.At)
	return in
}

func (b *browserTools) found(ctx context.Context, call model.FunctionCall,
	words string) (toolOutput, bool) {

	started := time.Now()
	b.said(EventBrowserIntent, map[string]any{
		"tool": call.Name, "detail": call.String(),
	})
	out := prompts.FoundOutput{Tabs: prompts.TabLine(b.tabs, b.tabs), Words: words}

	snapshot, err := b.readAddressed(ctx)
	if err != nil {
		out.Err = err.Error()
	} else {
		_, body := prompts.ReadTabs(snapshot)
		out.Lines, out.More = matchingLines(body, words, prompts.FindMatches)
	}
	output := prompts.FoundAnswer(out)
	b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
	b.said(EventBrowserResult, map[string]any{
		"tool": call.Name, "detail": call.String(), "outcome": oneLine(output),
		"durationMs": time.Since(started).Milliseconds(),
	})
	return toolOutput{Output: output}, true
}

func matchingLines(snapshot, words string, limit int) ([]string, int) {
	wanted := strings.ToLower(words)
	out, more := []string{}, 0
	for _, line := range strings.Split(snapshot, "\n") {
		if strings.TrimSpace(line) == "" || !strings.Contains(strings.ToLower(line), wanted) {
			continue
		}

		if isSnapshotHeader(line) {
			continue
		}
		if len(out) >= limit {
			more++
			continue
		}
		out = append(out, line)
	}
	return out, more
}

var snapshotHeaders = []string{"```", "- Page URL:", "- Page Title:", "- Page Snapshot:"}

func isSnapshotHeader(line string) bool {
	trimmed := strings.TrimSpace(line)
	for _, header := range snapshotHeaders {
		if strings.HasPrefix(trimmed, header) {
			return true
		}
	}
	return false
}
