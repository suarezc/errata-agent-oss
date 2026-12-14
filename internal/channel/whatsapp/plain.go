package whatsapp

import (
	"regexp"
	"strings"
)

func plain(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = plainLine(line)
	}
	return strings.Join(lines, "\n")
}

var (
	markdownLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	addressIn    = regexp.MustCompile(`https?://[^\s)\]>]+`)
	tracking     = regexp.MustCompile(`[?&]utm_[a-z]+=[^&\s)]*`)
)

func links(line string) string {
	line = markdownLink.ReplaceAllString(line, "$1 — $2")
	return untracked(line)
}

func untracked(line string) string {
	return addressIn.ReplaceAllStringFunc(line, func(url string) string {
		url = tracking.ReplaceAllStringFunc(url, func(m string) string {
			if strings.HasPrefix(m, "?") {
				return "?"
			}
			return ""
		})
		url = strings.ReplaceAll(url, "?&", "?")
		return strings.TrimRight(url, "?&")
	})
}

func plainLine(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	switch {
	case strings.HasPrefix(trimmed, "#"):

		trimmed = strings.TrimLeft(strings.TrimLeft(trimmed, "#"), " ")
	case strings.HasPrefix(trimmed, "- "), strings.HasPrefix(trimmed, "* "):

		trimmed = "• " + trimmed[2:]
	}
	return indent + links(emphasis(trimmed))
}

func emphasis(line string) string {
	for strings.Count(line, "**") >= 2 {
		line = strings.Replace(line, "**", "*", 2)
	}
	return strings.ReplaceAll(line, "**", "")
}
