package main

import "strings"

// linksLine is the start-up line that names the address the agent's links to
// the owner start with: vault asks, the home page, shared files.
func linksLine(base string) string {
	if strings.HasPrefix(base, "https://") {
		return "links: " + base
	}
	return "links: " + base + " — plain http, reachable only from this network\n" +
		"    the vault and home links the agent sends start with this address\n" +
		"    set ERRATA_AGENT_PUBLIC_URL to an https address before typing a password or a card into one (docs/TUNNEL.md)"
}
