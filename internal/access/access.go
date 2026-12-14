package access

import (
	"encoding/json"
	"net/url"
	"strings"

	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/store"
)

const (
	EventPlan        = "plan.access"
	EventReplanAdded = "replan.access_added"

	EventDerived = "access.derived"
)

type Declaration struct {
	Needs []parse.Need `json:"needs"`
	Count int          `json:"count"`

	Via string `json:"via,omitempty"`
}

func Of(needs []parse.Need) Declaration {
	return Declaration{Needs: needs, Count: len(needs)}
}

func Declared(events []store.Event) []parse.Need {
	sets := [][]parse.Need{}
	for _, event := range events {
		switch event.Type {
		case EventPlan, EventReplanAdded, EventDerived:
		default:
			continue
		}
		var payload Declaration
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		sets = append(sets, payload.Needs)
	}
	return parse.MergeNeeds(sets...)
}

var families = map[string]string{
	"accounts.google.com": "google",
	"gmail.com":           "google",
	"mail.google.com":     "google",
	"calendar.google.com": "google",
}

func Family(domain string) string {
	return families[parse.AccessDomain(domain)]
}

func Covers(needs []parse.Need, class parse.AccessClass, host string) bool {
	host = parse.AccessDomain(host)
	if host == "" {
		return false
	}
	for _, need := range needs {

		domain := parse.AccessDomain(need.Domain)
		if need.Class != class || domain == parse.AccessWeb {
			continue
		}
		if domain == host {
			return true
		}
		if family := Family(domain); family != "" && family == Family(host) {
			return true
		}
	}
	return false
}

func Hosts(needs []parse.Need, class parse.AccessClass) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, need := range needs {
		domain := parse.AccessDomain(need.Domain)
		if need.Class != class || seen[domain] {
			continue
		}
		seen[domain] = true
		out = append(out, domain)
	}
	return out
}

func HostOf(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return parse.AccessDomain(parsed.Hostname())
}
