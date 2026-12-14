package runner

import (
	"context"

	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/vault"
)

const (
	securityCode = "9427"
	cardOnFile   = "4111111111110042"

	storedCode = "5183"
)

func vaultUnder(t *testing.T) (*accountTools, *vault.Vault) {
	t.Helper()
	a := accountsUnder(t)
	held := vault.New(a.store)
	a.tools.runner.Vault = held
	return a, held
}

func (a *accountTools) askOwner(t *testing.T, arguments string) toolOutput {
	t.Helper()
	out, handled := a.tools.owners(context.Background()).vaultTools(model.FunctionCall{
		ID: "v1", Name: schema.RequestFromOwnerTool, Arguments: json.RawMessage(arguments),
	})
	if !handled {
		t.Fatal("request_from_owner was not one of the worker's tools")
	}
	return out
}

func (a *accountTools) vaultList(t *testing.T) string {
	t.Helper()
	out, handled := a.tools.owners(context.Background()).vaultTools(model.FunctionCall{
		ID: "l1", Name: schema.VaultListTool, Arguments: json.RawMessage("{}"),
	})
	if !handled {
		t.Fatal("vault_list was not one of the worker's tools")
	}
	var listed schema.VaultListResult
	if err := json.Unmarshal([]byte(out.Output), &listed); err != nil {
		t.Fatal(err)
	}
	return listed.Held
}

func keyIn(t *testing.T, question string) string {
	t.Helper()
	at := strings.Index(question, vault.AskPath)
	if at < 0 {
		t.Fatalf("the question carries no link:\n%s", question)
	}
	return strings.Fields(question[at+len(vault.AskPath):])[0]
}

func vaultFillCall(id, kind, name, field, label, at string) model.FunctionCall {
	args := map[string]string{
		"kind": kind, "name": name, "field": field, "label": label,
	}
	if at != "" {
		args["at"] = at
	}
	raw, _ := json.Marshal(args)
	return model.FunctionCall{ID: id, Name: schema.VaultFillTool, Arguments: raw}
}

func TestTheOwnerGivesACodeByLinkAndOnlyTheFormEverSeesIt(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "expiry": "09/28", "name": "Alex Rivera", "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}

	why := "Hostelworld needs the security code for the Visa ending 0042 to reach the " +
		"review page"
	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["cvv"],"why":`+
		strconvQuote(why)+`}`)

	if out.Asked == "" {
		t.Fatal("the request did not end the step, so nothing was put to the owner")
	}
	lines := strings.Split(out.Asked, "\n")
	if len(lines) != 3 {
		t.Fatalf("the question is not three lines:\n%s", out.Asked)
	}
	if lines[0] != why {
		t.Errorf("the first line is %q", lines[0])
	}
	if !strings.Contains(lines[1], vault.AskPath) {
		t.Errorf("the second line is not the link: %q", lines[1])
	}
	if lines[2] != "The link works once and expires in 30 minutes." {
		t.Errorf("the third line is %q", lines[2])
	}

	for _, gone := range []string{"take over", "live view", "held open"} {
		if strings.Contains(strings.ToLower(out.Asked), gone) {
			t.Errorf("the question offers the browser: %s", out.Asked)
		}
	}

	requested := eventOfType(t, a, vault.EventRequested)
	if requested["kind"] != "card" || requested["name"] != "0042" {
		t.Errorf("vault.requested = %v", requested)
	}
	key := keyIn(t, out.Asked)
	if strings.Contains(jsonOf(t, requested), key) {
		t.Errorf("the event carries the one-time key: %v", requested)
	}

	_, given, err := held.Answer(key, map[string]string{"cvv": securityCode})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(given, ",") != "cvv" {
		t.Fatalf("the fields that arrived are %v", given)
	}

	if fields, _, _ := a.store.VaultFields(vault.KindCard, "0042"); fields["cvv"] != securityCode {
		t.Error("the security code the owner gave is not on file")
	}

	filled, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("v2", "card", "0042", "cvv", "Security code", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if strings.Contains(filled.Output, securityCode) {
		t.Errorf("the answer to fill carries the code:\n%s", filled.Output)
	}
	calls := a.tools.session.(*browser.FakeSession).Calls()
	if !anyContains(calls, securityCode) {
		t.Fatalf("the code never reached the page: %v", calls)
	}

	turns := jsonOf(t, a.turns(t))
	if strings.Contains(turns, securityCode) {
		t.Errorf("the step's log carries the code: %s", turns)
	}
	for _, want := range []string{schema.VaultFillTool, "cvv"} {
		if !strings.Contains(turns, want) {
			t.Errorf("the record does not say %q was typed: %s", want, turns)
		}
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if raw := jsonOf(t, events); strings.Contains(raw, securityCode) {
		t.Errorf("an event carries the code: %s", raw)
	}
}

func TestAFillThatNeverReachedThePageLeavesTheCodeOnFile(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["cvv"],"why":"the code"}`)
	if _, _, err := held.Answer(keyIn(t, out.Asked),
		map[string]string{"cvv": securityCode}); err != nil {
		t.Fatal(err)
	}
	stale, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("v3", "card", "0042", "cvv", "Security code", "ref=f1e41"))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !strings.Contains(stale.Output, staleRefLine) {
		t.Fatalf("the fill did not fail on a ref from another page:\n%s", stale.Output)
	}
	before := len(a.tools.session.(*browser.FakeSession).Calls())

	if _, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("v4", "card", "0042", "cvv", "Security code", "")); !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	calls := a.tools.session.(*browser.FakeSession).Calls()[before:]
	if !anyContains(calls, securityCode) {
		t.Fatalf("a fill that never reached the page took the code with it: %v", calls)
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == vault.EventRefused {
			t.Errorf("a fill that never reached the page was counted: %s", event.Payload)
		}
	}
}

func TestTheCardOnFileFillsAsOftenAsAFormAsks(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{"number": cardOnFile}); err != nil {
		t.Fatal(err)
	}
	fill := vaultFillCall("v5", "card", "0042", "number", "Card number", "")
	for range 2 {
		if _, _, handled := a.tools.locator(t.Context(), fill); !handled {
			t.Fatal("vault_fill was not one of the worker's own tools")
		}
	}
	calls := a.tools.session.(*browser.FakeSession).Calls()
	typed := 0
	for _, call := range calls {
		if strings.Contains(call, cardOnFile) {
			typed++
		}
	}
	if typed != 2 {
		t.Fatalf("the card number reached the page %d times: %v", typed, calls)
	}
	if raw := jsonOf(t, a.turns(t)); strings.Contains(raw, cardOnFile) {
		t.Errorf("the step's log carries the card number: %s", raw)
	}
}

func TestAStoredCodeFillsOnTheHostTheRecordCarries(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "cvv": storedCode,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("p1", "card", "0042", "cvv", "Security code", "")); !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), storedCode) {
		t.Fatal("the stored code never reached the page")
	}

	turns := jsonOf(t, a.turns(t))
	if strings.Contains(turns, storedCode) {
		t.Errorf("the step's log carries the code: %s", turns)
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if raw := jsonOf(t, events); strings.Contains(raw, storedCode) {
		t.Errorf("an event carries the code: %s", raw)
	}
}

func TestALoginIsNotBoundToADeclaredHost(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, `- Page URL: https://nowhere.example/login
- Page Title: Sign in`)
	if _, err := a.store.SetNamedAccount("nowhere.example (alex@errata.example)",
		"nowhere.example", "alex@errata.example", "hunter2!correct-horse"); err != nil {
		t.Fatal(err)
	}
	if _, _, handled := a.tools.locator(t.Context(), vaultFillCall("p6", vault.KindLogin,
		"nowhere.example (alex@errata.example)", "password", "Password", "")); !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), "hunter2") {
		t.Fatal("a login was refused for want of a declaration")
	}
}

func TestAskingForACodeThatIsOnFileIsAnsweredAtOnce(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "cvv": storedCode,
	}); err != nil {
		t.Fatal(err)
	}
	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["cvv"],"why":"the code"}`)
	if out.Asked != "" {
		t.Errorf("the step stopped for something already on file: %q", out.Asked)
	}
	for _, want := range []string{RequestHeld, "cvv"} {
		if !strings.Contains(out.Output, want) {
			t.Errorf("the worker was told:\n%s", out.Output)
		}
	}
	if strings.Contains(out.Output, storedCode) {
		t.Errorf("the answer carries the code:\n%s", out.Output)
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == vault.EventRequested {
			t.Errorf("a link was sent for something on file: %+v", event)
		}
	}
}

func TestAFieldWithNothingOnFileTypesNothingAndSaysSo(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	out, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("v6", "card", "0042", "cvv", "Security code", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !strings.Contains(out.Output,
		"the owner has no security code on file for the card ending 0042") {
		t.Errorf("the answer does not say what is missing:\n%s", out.Output)
	}
	for _, instruction := range []string{"request_from_owner", "Ask", "ask for"} {
		if strings.Contains(out.Output, instruction) {
			t.Errorf("the answer tells the model what to do (%q):\n%s", instruction, out.Output)
		}
	}
	if anyContains(a.tools.session.(*browser.FakeSession).Actions(), "Security code") {
		t.Error("it went to the page with nothing to type")
	}
	refused := eventOfType(t, a, vault.EventRefused)
	if refused["field"] != "cvv" || refused["reason"] != "nothing on file" {
		t.Errorf("vault.refused = %v", refused)
	}
}

func TestWithNoVaultTheRequestIsRefusedAndTheStepGoesOn(t *testing.T) {
	a := accountsUnder(t)
	out := a.askOwner(t, `{"kind":"card","name":"0042","fields":["cvv"],"why":"the code"}`)
	if out.Asked != "" {
		t.Errorf("a server with no vault asked the owner something: %q", out.Asked)
	}
	if !strings.Contains(out.Output, schema.ReasonNotOnThisServer) {
		t.Errorf("the worker was not told why: %q", out.Output)
	}
}

func TestVaultListSaysWhatThereIsAndNeverWhatItSays(t *testing.T) {
	a, held := vaultUnder(t)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "brand": "Visa", "expiry": "09/28"}); err != nil {
		t.Fatal(err)
	}
	out, handled := a.tools.owners(context.Background()).vaultTools(model.FunctionCall{
		ID: "v6", Name: schema.VaultListTool, Arguments: json.RawMessage("{}"),
	})
	if !handled {
		t.Fatal("vault_list was not one of the worker's tools")
	}
	if !strings.Contains(out.Output, "card 0042") || strings.Contains(out.Output, cardOnFile) {
		t.Errorf("vault_list answered:\n%s", out.Output)
	}
}

func eventOfType(t *testing.T, a *accountTools, kind string) map[string]any {
	t.Helper()
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != kind {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(events[i].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}
	t.Fatalf("no %s event was written", kind)
	return nil
}

func jsonOf(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func anyContains(values []string, want string) bool {
	for _, value := range values {
		if strings.Contains(value, want) {
			return true
		}
	}
	return false
}

func strconvQuote(text string) string {
	raw, _ := json.Marshal(text)
	return string(raw)
}

func TestACardFillsWithNothingDeclared(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{"number": cardOnFile}); err != nil {
		t.Fatal(err)
	}
	if _, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("c1", "card", "0042", "number", "Card number", "")); !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), cardOnFile) {
		t.Fatal("a card was refused with nothing to refuse it")
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == vault.EventRefused {
			t.Errorf("vault.refused was written: %s", event.Payload)
		}
	}
}

func cardNameIn(t *testing.T, answer string) string {
	t.Helper()
	var listed schema.VaultListResult
	if err := json.Unmarshal([]byte(answer), &listed); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(listed.Held, "\n") {
		rest, found := strings.CutPrefix(strings.TrimSpace(line), vault.KindCard+" ")
		if !found {
			continue
		}
		if at := strings.Index(rest, " ("); at >= 0 {
			rest = rest[:at]
		}
		return rest
	}
	t.Fatalf("vault_list named no card:\n%s", listed.Held)
	return ""
}

func TestTheNameVaultListPrintsIsTheNameTheOtherToolsTake(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "expiry": "09/28", "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}
	listed, handled := a.tools.owners(context.Background()).vaultTools(model.FunctionCall{
		ID: "n1", Name: schema.VaultListTool, Arguments: json.RawMessage("{}"),
	})
	if !handled {
		t.Fatal("vault_list was not one of the worker's tools")
	}
	name := cardNameIn(t, listed.Output)
	if strings.ContainsAny(name, "•·") {
		t.Fatalf("vault_list names the card %q, and a name is not a masked value", name)
	}

	out := a.askOwner(t, `{"kind":"card","name":`+strconvQuote(name)+
		`,"fields":["cvv"],"why":"the code"}`)
	if _, _, err := held.Answer(keyIn(t, out.Asked),
		map[string]string{"cvv": securityCode}); err != nil {
		t.Fatal(err)
	}
	items, err := a.store.ListVaultItems()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("the owner's answer left %d cards on file: %+v", len(items), items)
	}
	fields, _, _ := a.store.VaultFields(vault.KindCard, items[0].Name)
	if fields["number"] != cardOnFile || fields["cvv"] != securityCode {
		t.Fatalf("one card does not hold both the number and the code: %v", items[0].Name)
	}

	for _, one := range []struct{ field, label, want string }{
		{"number", "Card number", cardOnFile},
		{"cvv", "Security code", securityCode},
	} {
		before := len(a.tools.session.(*browser.FakeSession).Calls())
		if _, _, handled := a.tools.locator(t.Context(),
			vaultFillCall("n2", "card", name, one.field, one.label, "")); !handled {
			t.Fatal("vault_fill was not one of the worker's own tools")
		}
		calls := a.tools.session.(*browser.FakeSession).Calls()[before:]
		if !anyContains(calls, one.want) {
			t.Errorf("the %s never reached the page under the name vault_list gave: %v",
				one.field, calls)
		}
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == vault.EventRefused {
			t.Errorf("the name vault_list gave was refused: %s", event.Payload)
		}
	}
}
