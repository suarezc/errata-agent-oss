package main

import (
	"strings"
	"testing"
)

func TestTheBannerWarnsWhenLinksArePlainHTTP(t *testing.T) {
	if got := linksLine("https://agent.example.com"); got != "links: https://agent.example.com" {
		t.Errorf("an https base gets %q", got)
	}
	got := linksLine("http://192.168.1.50:3839")
	for _, want := range []string{"links: http://192.168.1.50:3839", "plain http", "ERRATA_AGENT_PUBLIC_URL"} {
		if !strings.Contains(got, want) {
			t.Errorf("an http base gets %q, which does not say %q", got, want)
		}
	}
}
