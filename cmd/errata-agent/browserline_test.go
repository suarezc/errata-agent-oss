package main

import (
	"testing"

	"errata-agent/internal/browser"
)

func TestTheBannerNamesTheBrowser(t *testing.T) {
	for _, c := range []struct {
		pages browser.Provider
		unset bool
		want  string
	}{
		{pages: browser.NewFake(),
			want: "browser: FAKE — no real pages are visited, and what the agent says it saw in a browser is not real\n" +
				"    for a real browser set ERRATA_AGENT_BROWSER to one of:\n" +
				"      local   Chromium on this machine (README, \"Browser\", lists what to install)\n" +
				"      kernel  a hosted browser; also set KERNEL_API_KEY"},
		{pages: browser.NewLocal(t.TempDir()),
			want: "browser: local — a headful Chromium on this box, from display :100"},
		{pages: &browser.KernelProvider{}, want: "browser: kernel"},
		{pages: nil, want: "browser: none"},
		{pages: browser.NewFake(), unset: true,
			want: "browser: NONE — the agent can search and read pages, and a browser_open call tells it no browser is configured\n" +
				"    for a real browser set ERRATA_AGENT_BROWSER to one of:\n" +
				"      local   Chromium on this machine (README, \"Browser\", lists what to install)\n" +
				"      kernel  a hosted browser; also set KERNEL_API_KEY"},
	} {
		if got := browserLine(c.pages, !c.unset); got != c.want {
			t.Errorf("browserLine = %q, want %q", got, c.want)
		}
	}
}
