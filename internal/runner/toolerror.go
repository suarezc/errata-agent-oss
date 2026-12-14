package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func StripANSI(text string) string { return ansiEscape.ReplaceAllString(text, "") }

var (
	reTimeout = regexp.MustCompile(`(?i)timeout\s+(\d+)\s*ms\s+exceeded`)

	reStaleRef = regexp.MustCompile(`[Rr]ef\s+([A-Za-z0-9_.:-]+)\s+not found`)

	reResolved = regexp.MustCompile(`locator resolved to|element is visible, enabled and stable`)
)

func PlainToolError(tool, raw string) string {
	text := strings.TrimSpace(StripANSI(raw))
	if text == "" {
		return "the " + actionWord(tool) + " returned no output"
	}
	if found := reStaleRef.FindStringSubmatch(text); found != nil {

		return fmt.Sprintf("the ref %s is not on this page: %s", found[1], staleRefLine)
	}

	if intercepted(text) {
		return "the " + actionWord(tool) + " did not land: the control is on the page and " +
			"something is drawn on top of it"
	}
	if found := reTimeout.FindStringSubmatch(text); found != nil {
		waited := "a while"
		if ms, err := strconv.Atoi(found[1]); err == nil {
			waited = waitedFor(ms)
		}
		if line := resolvedLine(text); line != "" {
			return fmt.Sprintf("the %s timed out after %s; the driver's log says %q",
				actionWord(tool), waited, line)
		}
		return fmt.Sprintf("the %s timed out after %s", actionWord(tool), waited)
	}
	return firstLine(text)
}

func actionWord(tool string) string {
	word := strings.TrimSpace(strings.TrimPrefix(tool, "browser_"))
	if word == "" {
		return "action"
	}
	return strings.ReplaceAll(word, "_", " ")
}

func waitedFor(ms int) string {
	if ms%1000 == 0 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	if ms > 1000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	return fmt.Sprintf("%dms", ms)
}

const PlainErrorChars = 300

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > PlainErrorChars {
			line = strings.TrimSpace(line[:PlainErrorChars]) + "…"
		}
		return line
	}
	return "the browser returned no output"
}

func resolvedLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "- "))
		if !reResolved.MatchString(line) {
			continue
		}
		if len(line) > PlainErrorChars {
			line = strings.TrimSpace(line[:PlainErrorChars]) + "…"
		}
		return line
	}
	return ""
}
