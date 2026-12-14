package prompts

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func SiteOfPage(snapshot string) string {
	for _, line := range strings.Split(snapshot, "\n") {
		line = strings.TrimSpace(line)
		rest, found := strings.CutPrefix(line, "- Page URL:")
		if !found {
			continue
		}
		parsed, err := url.Parse(strings.TrimSpace(rest))
		if err != nil {
			return ""
		}
		return strings.ToLower(parsed.Hostname())
	}
	return ""
}

func CredentialsArgsRecorded(in schema.CredentialsStoreArgs) string {
	redacted := map[string]any{
		"name":     in.Name,
		"site":     in.Site,
		"username": in.Username,
		"password": fmt.Sprintf("%d chars (not recorded)", len(in.Password)),
		"also":     in.Also,
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		return `{"password":"(not recorded)"}`
	}
	return string(encoded)
}

func RecordedArguments(call model.FunctionCall) string {
	if call.Name != schema.CredentialsStoreTool {
		return ""
	}
	return CredentialsArgsRecorded(schema.CredentialsCall(call.Arguments))
}

func AccountsLine(accounts []store.Account) string {
	if len(accounts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(accounts))
	for _, account := range accounts {
		parts = append(parts, account.Name)
	}
	return "logins on file, by name: " + strings.Join(parts, ", ")
}
