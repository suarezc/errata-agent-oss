package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/store"
)

func WakeEntry(b *strings.Builder, wake store.Wake, zone string) {
	fmt.Fprintf(b, "<wake id=%q kind=%q at=%q", wake.ID, string(wake.Kind),
		Stamp(wake.At, zone))
	if wake.Every != "" {
		fmt.Fprintf(b, " every=%q", wake.Every)
	}
	if wake.TaskID != "" {
		fmt.Fprintf(b, " task=%q", wake.TaskID)
	}
	if wake.LastFired != "" {
		fmt.Fprintf(b, " fired=%q", Stamp(wake.LastFired, zone))
	}

	if wake.Ended != "" {
		fmt.Fprintf(b, " ended=%q", Stamp(wake.Ended, zone))
	}
	if wake.Verdict != "" {
		fmt.Fprintf(b, " verdict=%q judged=%q falses=\"%d\"", wake.Verdict,
			Stamp(wake.JudgedAt, zone), wake.Falses)
	}
	b.WriteString(">\n")
	fmt.Fprintf(b, "<prompt>\n%s\n</prompt>\n", strings.TrimSpace(wake.Prompt))
	if trigger := strings.TrimSpace(wake.Trigger); trigger != "" {
		fmt.Fprintf(b, "<trigger>\n%s\n</trigger>\n", trigger)
	}
	for _, part := range [][2]string{{"watch", wake.Watch}, {"deliverable", wake.Deliverable},
		{"stop", wake.Stop}} {
		if text := strings.TrimSpace(part[1]); text != "" {
			fmt.Fprintf(b, "<%s>\n%s\n</%s>\n", part[0], text, part[0])
		}
	}
	b.WriteString("</wake>\n")
}
