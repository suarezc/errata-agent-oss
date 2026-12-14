package prompts

import (
	"fmt"
	"strings"
	"time"
)

type Progress struct {
	Browser string `json:"browser,omitempty"`

	Host string `json:"host,omitempty"`
	Page string `json:"page,omitempty"`

	Hands int `json:"hands,omitempty"`

	LastHand   string `json:"lastHand,omitempty"`
	LastHandAt string `json:"lastHandAt,omitempty"`

	LastHandMs int64 `json:"lastHandMs,omitempty"`

	Refused int `json:"refused,omitempty"`

	Tools      int    `json:"tools,omitempty"`
	LastTool   string `json:"lastTool,omitempty"`
	LastToolAt string `json:"lastToolAt,omitempty"`

	Artifacts []string `json:"artifacts,omitempty"`
}

func (p Progress) Empty() bool {
	return p.Browser == "" && p.Host == "" && p.Hands == 0 && p.Tools == 0 &&
		len(p.Artifacts) == 0
}

func (p Progress) Line(kind string) string {
	parts := []string{}
	if opened := strings.TrimSpace(kind + " " + p.Browser); opened != "" {
		parts = append(parts, opened)
	}
	if p.Host != "" {
		at := p.Host
		if p.Page != "" {
			at += "/" + p.Page
		}
		parts = append(parts, "on "+at)
	}
	if p.Hands > 0 {
		hands := tally(p.Hands, "hand", "hands")
		if p.LastHand != "" {
			hands += ", last: " + p.LastHand
			if age := ago(p.LastHandAt); age != "" {
				hands += " " + age
			}
			if took := lasted(p.LastHandMs); took != "" {
				hands += " (" + took + ")"
			}
		}
		switch {
		case p.Refused == 1:
			hands += ", the last one refused"
		case p.Refused > 1:
			hands += fmt.Sprintf(", %d refused in a row", p.Refused)
		}
		parts = append(parts, hands)
	}
	if p.Tools > 0 {
		tools := tally(p.Tools, "tool call", "tool calls")
		if p.LastTool != "" {
			tools += ", last: " + p.LastTool
			if age := ago(p.LastToolAt); age != "" {
				tools += " " + age
			}
		}
		parts = append(parts, tools)
	}
	if len(p.Artifacts) > 0 {
		titles := make([]string, 0, len(p.Artifacts))
		for _, title := range p.Artifacts {
			titles = append(titles, fmt.Sprintf("%q", oneLine(title)))
		}
		parts = append(parts, "artifacts: "+strings.Join(titles, ", "))
	}
	return strings.Join(parts, " · ")
}

func ProgressLine(b *strings.Builder, kind string, progress *Progress) {
	if progress == nil || progress.Empty() {
		return
	}
	if line := progress.Line(kind); line != "" {
		fmt.Fprintf(b, "<progress>%s</progress>\n", line)
	}
}

func ago(at string) string {
	when, err := time.Parse(time.RFC3339, strings.TrimSpace(at))
	if err != nil {
		return ""
	}
	elapsed := Now().Sub(when)
	if elapsed < 0 {
		elapsed = 0
	}
	switch {
	case elapsed < time.Minute:
		return fmt.Sprintf("%d s ago", int(elapsed.Seconds()))
	case elapsed < time.Hour:
		return fmt.Sprintf("%d min ago", int(elapsed.Minutes()))
	case elapsed < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(elapsed.Hours()))
	default:
		return fmt.Sprintf("%d d ago", int(elapsed.Hours()/24))
	}
}

func lasted(ms int64) string {
	switch {
	case ms <= 0:
		return ""
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60000:
		return fmt.Sprintf("%d s", (ms+500)/1000)
	default:
		return fmt.Sprintf("%d min", (ms+30000)/60000)
	}
}

func tally(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
