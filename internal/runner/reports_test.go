package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/vault"
)

// A tool result says what happened and never what to do next.
var instructing = []string{
	"browser_open", "request_from_owner", "vault_fill", "Open one", "Click", "name it",
	"Ask", "ask for", "Read the", "treat", "try", "should", "must", "please", "instead",
	"first",
}

func TestTheRefusalsOfTheHandsReportAndDoNotInstruct(t *testing.T) {
	said := []string{NoBrowserOpen, nothingOnFile(vault.KindCard, "0042", "cvv"),
		expiryWrongLine(vault.ExpiryFill{}, &vault.ExpiryFill{})}
	for _, name := range []string{schema.LocatorClick, schema.LocatorFill, schema.LocatorType,
		schema.LocatorSelect, schema.LocatorCheck, schema.LocatorPress, schema.LookTool} {
		_, refusal := locatorAttempts(model.FunctionCall{Name: name,
			Arguments: json.RawMessage(`{}`)})
		if refusal == "" && name != schema.LookTool {
			t.Errorf("%s with nothing given was not refused", name)
		}
		said = append(said, refusal)
	}
	for _, text := range said {
		for _, instruction := range instructing {
			if strings.Contains(text, instruction) {
				t.Errorf("the result tells the model what to do (%q): %s", instruction, text)
			}
		}
	}
}
