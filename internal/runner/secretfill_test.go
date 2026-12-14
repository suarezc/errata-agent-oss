package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts"
	"errata-agent/internal/vault"
)

const (
	travelerName   = "TSA Known Traveler Number"
	travelerNumber = "TT8842193KX"
)

func (a *accountTools) fillsSecret(t *testing.T, page string) (string, bool) {
	t.Helper()
	a.onPage(t, "- Page URL: "+page+"\n- Page Title: Traveler details")
	a.tools.tabs = prompts.TabState{Index: 1, Count: 1, URL: page, Known: true}
	out, _, handled := a.tools.locator(t.Context(), vaultFillCall("s1", vault.KindSecret,
		travelerName, "value", "Known Traveler Number", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	return out.Output, anyContains(a.tools.session.(*browser.FakeSession).Calls(), travelerNumber)
}

func TestASecretFillsOnItsSiteAndOnTheHostTheOwnerApprovedAndNowhereElse(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, "- Page URL: https://www.united.com/en/us/traveler\n- Page Title: Travelers")
	asked := a.askOwner(t, `{"kind":"secret","name":"`+travelerName+`","site":null,`+
		`"fields":["value"],"why":"United asks for your Known Traveler Number."}`)
	request, found := held.Waiting(a.tools.step.ID)
	if asked.Asked == "" || !found || request.Site != "united.com" ||
		strings.Join(request.Fields, ",") != "value" {
		t.Fatalf("request = %+v\n%s", request, asked.Output)
	}
	if _, _, err := held.Answer(keyIn(t, asked.Asked),
		map[string]string{"value": travelerNumber}); err != nil {
		t.Fatal(err)
	}
	if listed := a.vaultList(t); !strings.Contains(listed,
		`secret "`+travelerName+`", fills on united.com`) ||
		strings.Contains(listed, travelerNumber) {
		t.Errorf("vault_list answered:\n%s", listed)
	}

	if out, typed := a.fillsSecret(t, "https://www.united.com/en/us/traveler"); !typed {
		t.Fatalf("the secret never reached its own site's form:\n%s", out)
	}
	if out, typed := a.fillsSecret(t, "https://www.delta.com/checkin"); typed {
		t.Fatalf("the secret filled on delta.com before the owner approved it:\n%s", out)
	}

	also := a.askOwner(t, `{"kind":"secret","name":"`+travelerName+`","site":null,`+
		`"also":"https://www.delta.com/checkin","fields":[],"why":"Delta asks for it too."}`)
	approval, found := held.Waiting(a.tools.step.ID)
	if also.Asked == "" || !found || approval.Also != "delta.com" || len(approval.Fields) != 0 {
		t.Fatalf("approval = %+v\n%s", approval, also.Output)
	}
	if _, _, err := held.Answer(keyIn(t, also.Asked),
		map[string]string{vault.AlsoField: "yes"}); err != nil {
		t.Fatal(err)
	}
	if out, typed := a.fillsSecret(t, "https://www.delta.com/checkin"); !typed {
		t.Fatalf("the secret was refused on the host the owner approved:\n%s", out)
	}

	out, typed := a.fillsSecret(t, "https://www.aa.com/checkin")
	if typed {
		t.Fatal("the secret filled on a third site")
	}
	want := "a secret fills only on its own site: this page is on aa.com, and the " +
		"secret fills on united.com, delta.com, so nothing was typed."
	if !strings.Contains(out, want) {
		t.Errorf("the worker was told:\n%s", out)
	}
	refused := eventOfType(t, a, EventCredentialRefused)
	if refused["kind"] != vault.KindSecret || refused["name"] != travelerName ||
		refused["host"] != "aa.com" || refused["reason"] != UntrustedHost {
		t.Errorf("credential.refused = %v", refused)
	}
	if used := eventsOfType(t, a.store, EventCredentialUsed); len(used) != 2 {
		t.Errorf("credential.used was written %d times for two fills", len(used))
	}
	if strings.Contains(jsonOf(t, a.turns(t)), travelerNumber) {
		t.Error("the step's log carries the secret")
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOf(t, events), travelerNumber) {
		t.Error("an event carries the secret")
	}
}

func TestASecretTheOwnerKeptWithNoSiteFillsNowhere(t *testing.T) {
	a, held := vaultUnder(t)
	if _, err := held.Put(vault.KindSecret, travelerName,
		map[string]string{"value": travelerNumber}); err != nil {
		t.Fatal(err)
	}
	out, typed := a.fillsSecret(t, "https://www.united.com/en/us/traveler")
	if typed {
		t.Fatal("a secret with no site filled")
	}
	if !strings.Contains(out, "the secret fills on no site") {
		t.Errorf("the worker was told:\n%s", out)
	}
}
