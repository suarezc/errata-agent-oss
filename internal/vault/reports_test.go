package vault

import (
	"strings"
	"testing"
)

// A tool result says what happened and never what to do next.
func TestTheRefusalsTheModelReadsReportAndDoNotInstruct(t *testing.T) {
	v := vaultUnder(t)
	said := []string{v.Tell()}
	for _, ask := range []Ask{
		{Kind: "passport", Fields: []string{"number"}, StepID: "step-1"},
		{Kind: KindCard, StepID: "step-1"},
		{Kind: KindLogin, Fields: []string{"password"}, StepID: "step-1"},
	} {
		if _, err := v.Request(ask); err != nil {
			said = append(said, err.Error())
		} else {
			t.Errorf("%+v was minted", ask)
		}
	}
	if _, err := RenderExpiry(Expiry{Month: 9, Year: 2027}, FieldShape{Tag: "select",
		Options: monthOptions("Visa", "Mastercard")}); err != nil {
		said = append(said, err.Error())
	} else {
		t.Error("a card-brand dropdown was taken for an expiry one")
	}
	for _, text := range said {
		for _, instruction := range []string{"vault_fill", "request_from_owner", "Read the",
			"name the", "Name the", "write it", "try", "should", "must", "please", "instead"} {
			if strings.Contains(text, instruction) {
				t.Errorf("the refusal tells the model what to do (%q): %s", instruction, text)
			}
		}
	}
}
