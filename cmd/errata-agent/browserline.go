package main

import (
	"fmt"

	"errata-agent/internal/browser"
)

const realBrowsers = "    for a real browser set " + browser.EnvBrowser + " to one of:\n" +
	"      local   Chromium on this machine (README, \"Browser\", lists what to install)\n" +
	"      kernel  a hosted browser; also set " + browser.EnvKernelKey

// browserLine is the start-up line that names the browser. configured is
// false when ERRATA_AGENT_BROWSER is unset.
func browserLine(pages browser.Provider, configured bool) string {
	if pages == nil {
		return "browser: none"
	}
	switch id := pages.ID(); id {
	case "kernel":
		return "browser: kernel"
	case "local":
		return fmt.Sprintf("browser: local — a headful Chromium on this box, from display :%d",
			browser.FirstDisplay)
	case "fake":
		if !configured {
			return "browser: NONE — the agent can search and read pages, and a browser_open call tells it no browser is configured\n" +
				realBrowsers
		}
		return "browser: FAKE — no real pages are visited, and what the agent says it saw in a browser is not real\n" +
			realBrowsers
	default:
		return "browser: " + id
	}
}
