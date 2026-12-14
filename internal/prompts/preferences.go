package prompts

import (
	"strings"

	promptfiles "errata-agent/prompts"
)

const preferenceHeadingMark = "## "

func HeadPassage(name string) string { return passageIn(promptfiles.Head, name) }

func passageIn(file, name string) string {
	body := "\n" + file
	mark := "\n" + preferenceHeadingMark + name + "\n"
	at := strings.Index(body, mark)
	if at < 0 {
		return ""
	}
	rest := body[at+len(mark):]
	if next := strings.Index(rest, "\n"+preferenceHeadingMark); next >= 0 {
		rest = rest[:next]
	}
	return strings.TrimSpace(rest)
}
