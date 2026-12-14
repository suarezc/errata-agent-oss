package prompts

import (
	"strings"
	"time"

	promptfiles "errata-agent/prompts"
)

func InboundSystem() string { return promptfiles.Agent }

func WithSources(text string, sources []string, n int) string {
	if len(sources) == 0 || n <= 0 {
		return text
	}
	if len(sources) > n {
		sources = sources[:n]
	}
	lines := make([]string, 0, len(sources))
	for _, source := range sources {
		lines = append(lines, "Source: "+source)
	}
	return text + "\n" + strings.Join(lines, "\n")
}

func Stamp(stored, timezone string) string {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(stored))
	if err != nil {
		return strings.TrimSpace(stored)
	}
	return InZone(parsed, timezone).Format(MomentFormat)
}
