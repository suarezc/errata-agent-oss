package parse

import (
	"encoding/json"
	"net/url"
	"strings"

	"errata-agent/internal/prompts/schema"
)

const (
	BrowserOpenMalformed = "browser_open_malformed"

	RuleBrowserOpenUnreadable = "browser_open_unreadable"
	RuleBrowserOpenURL        = "browser_open_url"
)

func BrowserOpenURL(args json.RawMessage) (address, why string, faulted *Fault) {
	var in schema.BrowserOpenArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return "", "", fault(BrowserOpenMalformed, RuleBrowserOpenUnreadable,
			"the arguments of browser_open are not the object its schema asks for: %s", err)
	}
	address = strings.TrimSpace(in.URL)
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", fault(BrowserOpenMalformed, RuleBrowserOpenURL,
			"browser_open takes one address, in full, beginning http:// or https:// — %q "+
				"is not one", address)
	}
	return address, strings.TrimSpace(in.Why), nil
}
