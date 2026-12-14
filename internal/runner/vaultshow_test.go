package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/vault"
)

func TestAskingForWhatIsAlreadyOnFileSendsNoLink(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")

	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["expiry"],`+
		`"why":"the checkout wants it","show":false}`)
	if out.Asked != "" {
		t.Errorf("a link went out for something already on file:\n%s", out.Asked)
	}
	if !strings.Contains(out.Output, RequestHeld) {
		t.Errorf("the answer does not say it is held:\n%s", out.Output)
	}
}

func TestAskingToShowWhatIsOnFileSendsTheOwnerALinkToIt(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")

	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["expiry"],`+
		`"why":"you asked when the Visa ending 0042 runs out","show":true}`)
	if out.Asked == "" {
		t.Fatal("nothing was put to the owner")
	}
	if !strings.Contains(out.Asked, vault.AskPath) {
		t.Errorf("the owner was told no link:\n%s", out.Asked)
	}
	if !strings.Contains(out.Output, RequestAsked) {
		t.Errorf("the answer does not say the owner was asked:\n%s", out.Output)
	}
	for _, gone := range []string{"09/27", "0927", cardOnFile} {
		if strings.Contains(out.Asked, gone) || strings.Contains(out.Output, gone) {
			t.Errorf("the value went into what the model and the owner read: %q", gone)
		}
	}
	requested := eventOfType(t, a, vault.EventRequested)
	if requested["show"] != true {
		t.Errorf("the record does not say the link was to show something: %v", requested)
	}
}

func TestAskingToShowWithNothingNamedStillSendsALink(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")

	out := a.askOwner(t, `{"kind":"card","name":null,"fields":[],`+
		`"why":"you asked what is on file","show":true}`)
	if out.Asked == "" {
		t.Fatal("nothing was put to the owner")
	}
	if !strings.Contains(out.Asked, vault.AskPath) {
		t.Errorf("the owner was told no link:\n%s", out.Asked)
	}
	if !strings.Contains(out.Output, RequestAsked) {
		t.Errorf("the answer does not say the owner was asked:\n%s", out.Output)
	}
}

func TestTheAgentSeatMintsAShowLinkForTheOwnerWhoAsked(t *testing.T) {
	s := scriptedStep(t, "tell the owner what their card expiry is")
	held := vault.New(s.store)
	s.runner.Vault = held
	cardWithExpiry(t, held, "09/27")

	hands := handsFor(t, s, schema.Agent)
	out, _, err := hands.Run(t.Context(), model.FunctionCall{
		Name: schema.RequestFromOwnerTool, Arguments: json.RawMessage(
			`{"kind":"card","name":"0042","fields":[],` +
				`"why":"you asked when the Visa ending 0042 runs out","show":true}`),
	})
	if err != nil {
		t.Fatalf("request_from_owner failed the run: %v", err)
	}
	if out.Asked == "" {
		t.Fatal("the agent put nothing to the owner")
	}
	if !strings.Contains(out.Asked, vault.AskPath) {
		t.Errorf("the owner was told no link:\n%s", out.Asked)
	}
	if !strings.Contains(out.Output, RequestAsked) {
		t.Errorf("the answer does not say the owner was asked:\n%s", out.Output)
	}
	for _, gone := range []string{"09/27", "0927", cardOnFile} {
		if strings.Contains(out.Asked, gone) || strings.Contains(out.Output, gone) {
			t.Errorf("the value went into what the model and the owner read: %q", gone)
		}
	}

	events, err := s.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Type != vault.EventRequested {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["show"] != true {
			t.Errorf("the record does not say the link was to show something: %v", payload)
		}
		found = true
	}
	if !found {
		t.Fatal("the agent's ask was not written down")
	}
}

func TestTheAgentSeatIsToldWhereTheOwnersOwnVaultPageIs(t *testing.T) {
	s := scriptedStep(t, "the owner asked to see their vault")
	held := vault.New(s.store)
	s.runner.Vault = held
	cardWithExpiry(t, held, "09/27")

	hands := handsFor(t, s, schema.Agent)
	out, _, err := hands.Run(t.Context(), model.FunctionCall{
		Name: schema.VaultListTool, Arguments: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("vault_list failed the run: %v", err)
	}
	want := owner.VaultURL(s.store)
	if want == "" {
		t.Fatal("this server has no owner page")
	}
	if !strings.Contains(out.Output, want) {
		t.Errorf("vault_list does not say where the owner's vault page is:\n%s", out.Output)
	}
	if strings.Contains(out.Output, cardOnFile) {
		t.Errorf("vault_list carried the card number:\n%s", out.Output)
	}
}

func TestShowingSomethingNotOnFileStillAsksForIt(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")

	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["cvv"],`+
		`"why":"the checkout wants the code","show":true}`)
	if out.Asked == "" {
		t.Fatal("nothing was put to the owner")
	}
	if !strings.Contains(out.Asked, "works once") {
		t.Errorf("a link with a field to fill does not say it is spent:\n%s", out.Asked)
	}
	if !strings.Contains(out.Output, "cvv") {
		t.Errorf("the answer does not name the field asked for:\n%s", out.Output)
	}
}

func TestAskingALoginOnFileToFillOnAnotherHostSendsALinkForTheYesAlone(t *testing.T) {
	a, held := vaultUnder(t)
	const name = "hostelworld.com (alex@errata.example)"
	if _, err := held.Store.SetNamedAccount(name, "hostelworld.com", "alex@errata.example",
		"pw"); err != nil {
		t.Fatal(err)
	}

	out := a.askOwner(t, `{"kind":"login","name":"`+name+`","fields":["password"],`+
		`"also":"hostelworld-2021-production.eu.auth0.com","site":"hostelworld.com",`+
		`"why":"Hostelworld signs in on its Auth0 page","show":false}`)
	if out.Asked == "" || !strings.Contains(out.Output, RequestAsked) {
		t.Fatalf("the owner was not asked for the yes:\n%s", out.Output)
	}
	requested := eventOfType(t, a, vault.EventRequested)
	if fields, _ := requested["fields"].([]any); len(fields) != 0 {
		t.Errorf("the owner was asked again for a password on file: %v", requested)
	}
	if requested["also"] != "hostelworld-2021-production.eu.auth0.com" {
		t.Errorf("the link asks to fill on %v", requested["also"])
	}
}
