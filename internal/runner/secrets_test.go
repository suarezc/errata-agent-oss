package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts/schema"
)

const wanderlogPassword = "hunter2!correct-horse"

func TestAFilledPasswordReachesTheFormAndNothingElse(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, `- Page URL: https://wanderlog.example/login
- Page Title: Sign in`)
	if _, err := a.store.SetNamedAccount("wanderlog (alex@example.com)", "wanderlog.example",
		"alex@example.com", wanderlogPassword); err != nil {
		t.Fatal(err)
	}

	out, _, handled := a.tools.locator(t.Context(), vaultFillCall("c2", "login",
		"wanderlog (alex@example.com)", "password", "Password", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if strings.Contains(out.Output, wanderlogPassword) {
		t.Errorf("the answer to vault_fill carries the password:\n%s", out.Output)
	}

	typed := false
	calls := a.tools.session.(*browser.FakeSession).Calls()
	for _, call := range calls {
		if strings.Contains(call, wanderlogPassword) {
			typed = true
		}
	}
	if !typed {
		t.Fatalf("the password never reached the page: %v", calls)
	}

	turns, err := json.Marshal(a.turns(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(turns), wanderlogPassword) {
		t.Errorf("the step's log carries the password: %s", turns)
	}

	for _, want := range []string{schema.VaultFillTool, "wanderlog (alex@example.com)",
		"password"} {
		if !strings.Contains(string(turns), want) {
			t.Errorf("the record does not say %q was typed: %s", want, turns)
		}
	}

	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), wanderlogPassword) {
		t.Errorf("an event carries the password: %s", raw)
	}
}

func TestASecretIsScrubbedInEveryWayItIsWritten(t *testing.T) {
	secrets := &Secrets{}
	secrets.Keep(`p@ss "w" &ord`)

	for _, written := range []string{
		`the form said p@ss "w" &ord back`,
		`{"text":"p@ss \"w\" &ord"}`,
		`<p>p@ss "w" &amp;ord</p>`,
	} {
		if scrubbed := secrets.Scrub(written); strings.Contains(scrubbed, "&ord") {
			t.Errorf("scrub(%q) = %q", written, scrubbed)
		} else if !strings.Contains(scrubbed, SecretMask) {
			t.Errorf("scrub(%q) = %q — it says nothing was taken out", written, scrubbed)
		}
	}

	payload := secrets.ScrubMap(map[string]any{
		"tool": "fill", "detail": `fill {"text":"p@ss \"w\" &ord"}`,
		"inner": map[string]any{"raw": `p@ss "w" &ord`},
	})
	if strings.Contains(payload["detail"].(string), "&ord") {
		t.Errorf("payload = %+v", payload)
	}
	if inner := payload["inner"].(map[string]any); strings.Contains(inner["raw"].(string), "&ord") {
		t.Errorf("payload = %+v", payload)
	}

	short := &Secrets{}
	short.Keep("abc")
	if short.Scrub("abcdef") != "abcdef" {
		t.Error("a value shorter than the floor was scrubbed")
	}
}

func TestAPageThatShowsAFilledValueBackDoesNotGiveItToTheModel(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, `- Page URL: https://wanderlog.example/login
- Page Title: Sign in
- Page Snapshot:
  - textbox "Password": `+wanderlogPassword)
	if _, err := a.store.SetNamedAccount("wanderlog (alex@example.com)", "wanderlog.example",
		"alex@example.com", wanderlogPassword); err != nil {
		t.Fatal(err)
	}
	out, _, handled := a.tools.locator(t.Context(), vaultFillCall("c2", "login",
		"wanderlog (alex@example.com)", "password", "Password", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if strings.Contains(out.Output, wanderlogPassword) {
		t.Errorf("the page's text reached the model with the password in it:\n%s", out.Output)
	}
	if !strings.Contains(out.Output, "Password") {
		t.Errorf("the page's text did not reach the model at all:\n%s", out.Output)
	}
}
