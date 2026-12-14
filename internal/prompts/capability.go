package prompts

import (
	"strings"

	promptfiles "errata-agent/prompts"
)

const CapabilityHeading = "### What this agent can do"

func Capability() string {
	body := promptfiles.Agent
	at := strings.Index(body, CapabilityHeading)
	if at < 0 {
		return ""
	}
	lines := strings.Split(body[at+len(CapabilityHeading):], "\n")
	said := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, "    ") {
			said = append(said, strings.TrimSpace(line))
			continue
		}
		if len(said) > 0 {
			break
		}
	}
	return strings.Join(said, " ")
}

func CapabilitySentences() []string {
	said := Capability()
	out := make([]string, 0, 8)
	for _, sentence := range strings.Split(said, ".") {
		if sentence = strings.TrimSpace(sentence); sentence != "" {
			out = append(out, sentence)
		}
	}
	return out
}
