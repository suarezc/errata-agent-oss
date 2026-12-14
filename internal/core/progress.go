package core

import (
	"encoding/json"
	"net/url"
	"strings"

	"errata-agent/internal/access"
	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const PageSegments = 2

const ProgressArtifacts = 5

func (c *Core) stepProgress(stepID string) *prompts.Progress {
	events, err := c.Store.EventsForStep(stepID)
	if err != nil {
		return nil
	}
	return progressOf(events)
}

func progressOf(events []store.Event) *prompts.Progress {
	out := prompts.Progress{}

	refused := []bool{}
	for _, event := range events {
		payload := payloadOf(event)
		switch event.Type {
		case runner.EventBrowserOpened:
			out.Browser = stringAt(payload, "browser")
		case runner.EventBrowserResult:
			out.Hands++
			outcome := stringAt(payload, "outcome")
			refused = append(refused, isRefusal(outcome))
			out.LastHand = handOf(stringAt(payload, "tool"), stringAt(payload, "detail"))
			out.LastHandAt = event.At
			out.LastHandMs = intAt(payload, "durationMs")

			if at := runner.PageURLOf(outcome); at != "" {
				out.Host, out.Page = pageOf(at)
			}
		case runner.EventToolCalled:
			out.Tools++
			out.LastTool, out.LastToolAt = stringAt(payload, "tool"), event.At
		case runner.EventArtifactCreated:
			if title := strings.TrimSpace(stringAt(payload, "title")); title != "" &&
				len(out.Artifacts) < ProgressArtifacts {
				out.Artifacts = append(out.Artifacts, title)
			}
		}
	}
	for i := len(refused) - 1; i >= 0 && refused[i]; i-- {
		out.Refused++
	}
	if out.Empty() {
		return nil
	}
	return &out
}

func isRefusal(outcome string) bool {
	for _, mark := range runner.RefusalMarks {
		if strings.Contains(outcome, mark) {
			return true
		}
	}
	return false
}

func handOf(tool, detail string) string {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return ""
	}
	args := argumentsOf(detail)
	if name := strings.TrimSpace(stringAt(args, "name")); name != "" {
		return tool + " " + named(name)
	}
	if role := strings.TrimSpace(stringAt(args, "role")); role != "" {
		return tool + " " + role
	}
	return tool
}

const HandChars = 40

func named(name string) string {
	return `"` + clip(oneLine(name), HandChars) + `"`
}

func argumentsOf(detail string) map[string]any {
	_, arguments, found := strings.Cut(strings.TrimSpace(detail), " ")
	if !found {
		return map[string]any{}
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || args == nil {
		return map[string]any{}
	}
	return args
}

func pageOf(address string) (host, page string) {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "", ""
	}
	host = access.HostOf(address)
	if host == "" {
		return "", ""
	}
	segments := []string{}
	for _, segment := range strings.Split(parsed.EscapedPath(), "/") {
		if segment = strings.TrimSpace(segment); segment == "" {
			continue
		}
		segments = append(segments, segment)
		if len(segments) == PageSegments {
			break
		}
	}
	return host, strings.Join(segments, "/")
}

func payloadOf(event store.Event) map[string]any {
	var payload map[string]any
	if err := json.Unmarshal(event.Payload, &payload); err != nil || payload == nil {
		return map[string]any{}
	}
	return payload
}

func stringAt(payload map[string]any, key string) string {
	s, _ := payload[key].(string)
	return s
}

func intAt(payload map[string]any, key string) int64 {
	switch n := payload[key].(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
