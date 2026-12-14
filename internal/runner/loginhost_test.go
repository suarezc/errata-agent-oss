package runner

import (
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const hostelPassword = "hunter2!correct-horse-battery"

const hostelLogin = "hostelworld.com (alex@errata.example)"

func loginUnder(t *testing.T, site, page string, been ...string) *accountTools {
	t.Helper()
	a := accountsUnder(t)
	a.tools.runner.Vault = vault.New(a.store)
	a.onPage(t, "- Page URL: "+page+"\n- Page Title: Sign in")
	a.tools.trail = &Trail{}
	for _, at := range been {
		a.tools.trail.Touch(at, time.Now())
	}
	a.tools.trail.Touch(page, time.Now())
	if _, err := a.store.SetNamedAccount(loginName(site), site, "alex@errata.example",
		hostelPassword); err != nil {
		t.Fatal(err)
	}
	return a
}

func loginName(site string) string {
	return store.AccountName(store.SiteHost(site), "alex@errata.example")
}

// fills types a login's password with vault_fill, and says whether it reached the page.
func (a *accountTools) fills(t *testing.T, login string) (string, bool) {
	t.Helper()
	out, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("f1", vault.KindLogin, login, "password", "Password", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	typed := anyContains(a.tools.session.(*browser.FakeSession).Calls(), hostelPassword)
	return out.Output, typed
}

func (a *accountTools) nowhere(t *testing.T) {
	t.Helper()
	if anyContains(a.tools.session.(*browser.FakeSession).Calls(), hostelPassword) {
		t.Fatal("the password reached the page")
	}
	if strings.Contains(jsonOf(t, a.turns(t)), hostelPassword) {
		t.Error("the step's log carries the password")
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOf(t, events), hostelPassword) {
		t.Error("an event carries the password")
	}
}

func TestALoginFillsOnItsOwnHost(t *testing.T) {
	a := loginUnder(t, "hostelworld.com", "https://hostelworld.com/login")
	out, typed := a.fills(t, hostelLogin)
	if !typed {
		t.Fatalf("the password never reached the site's own form:\n%s", out)
	}
	if strings.Contains(out, hostelPassword) {
		t.Errorf("the answer to vault_fill carries the password:\n%s", out)
	}
	if strings.Contains(jsonOf(t, a.turns(t)), hostelPassword) {
		t.Error("the step's log carries the password")
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOf(t, events), hostelPassword) {
		t.Error("an event carries the password")
	}
	login, _, _ := a.store.NamedLogin(hostelLogin)
	used := eventOfType(t, a, EventCredentialUsed)
	if used["integration"] != "hostelworld.com" || used["account"] != login.ID ||
		used["kind"] != vault.KindLogin || used["field"] != "password" ||
		used["host"] != "hostelworld.com" || used["stepId"] != a.tools.step.ID {
		t.Errorf("credential.used = %v", used)
	}
}

func TestALoginsUsernameFillsFromTheVaultAndStaysReadable(t *testing.T) {
	a := loginUnder(t, "hostelworld.com", "https://hostelworld.com/login")
	out, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("u1", vault.KindLogin, hostelLogin, "username", "Email", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), "alex@errata.example") {
		t.Fatalf("the username never reached the form:\n%s", out.Output)
	}
	if scrubbed := a.tools.secrets.Scrub("signed in as alex@errata.example"); strings.Contains(
		scrubbed, SecretMask) {
		t.Errorf("the username is kept out of the record as a secret: %q", scrubbed)
	}
}

func TestALoginFillsOnASubdomainOfItsOwnSite(t *testing.T) {
	a := loginUnder(t, "hostelworld.com", "https://secure.hostelworld.com/account/login")
	if _, typed := a.fills(t, hostelLogin); !typed {
		t.Fatal("a sign-in on the site's own subdomain was refused")
	}
}

func TestALoginFillsOnAnotherSiteOnlyOnceTheOwnerAllowedIt(t *testing.T) {
	name := loginName("accounts.google.com")
	a := loginUnder(t, "accounts.google.com", "https://gmail.com/signin")
	if _, typed := a.fills(t, name); typed {
		t.Fatal("the Google login filled on gmail.com before the owner allowed it")
	}
	if _, err := a.store.AllowLoginOn(name, "https://www.gmail.com/signin"); err != nil {
		t.Fatal(err)
	}
	if _, typed := a.fills(t, name); !typed {
		t.Fatal("the Google login was refused on gmail.com after the owner allowed it")
	}
}

func TestOneGoogleLoginFillsOnEveryGoogleHostAndOnNoLookalike(t *testing.T) {
	for page, want := range map[string]bool{
		"https://accounts.google.com/v3/signin/challenge/pwd": true,
		"https://mail.google.com/":                            true,
		"https://console.cloud.google.com/apis/credentials":   true,
		"https://accounts.google.com.sunrise-deals.example/":  false,
		"https://accounts-google.com/signin":                  false,
	} {
		a := loginUnder(t, "https://accounts.google.com", page)
		if _, typed := a.fills(t, loginName("accounts.google.com")); typed != want {
			t.Errorf("on %s the fill typed = %v", page, typed)
		}
	}
}

func TestALoginFillsInAFrameOnItsOwnSite(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.com/booking/sign-in
- Page Title: Sign in to continue your booking
- iframe "Sign in" [ref=f2]
  - textbox "Password" [ref=f2e7]`)
	if _, err := a.store.SetNamedAccount(hostelLogin, "hostelworld.com", "alex@errata.example",
		hostelPassword); err != nil {
		t.Fatal(err)
	}
	if _, typed := a.fills(t, hostelLogin); !typed {
		t.Fatal("a sign-in inside the site's own iframe was refused")
	}
}

func TestALoginIsRefusedOnAHostThatIsNotTheAccountsSite(t *testing.T) {
	a := loginUnder(t, "hostelworld.com", "https://sunrise-deals.example/connect",
		"https://sunrise-deals.example/")
	out, _ := a.fills(t, hostelLogin)
	a.nowhere(t)

	want := "a login fills only on its own site: this page is on sunrise-deals.example, " +
		"and the login fills on hostelworld.com, so nothing was typed."
	if !strings.Contains(out, want) {
		t.Errorf("the worker was told:\n%s", out)
	}
	for _, never := range []string{"a page to leave", "stop and say so"} {
		if strings.Contains(out, never) {
			t.Errorf("the refusal still tells the worker what to do (%q):\n%s", never, out)
		}
	}
	login, _, _ := a.store.NamedLogin(hostelLogin)
	refused := eventOfType(t, a, EventCredentialRefused)
	if refused["account"] != login.ID || refused["name"] != hostelLogin ||
		refused["kind"] != vault.KindLogin || refused["field"] != "password" ||
		jsonOf(t, refused["sites"]) != `["hostelworld.com"]` ||
		refused["host"] != "sunrise-deals.example" ||
		refused["reason"] != UntrustedHost || refused["stepId"] == "" {
		t.Errorf("credential.refused = %v", refused)
	}
}

func TestTheSitesOwnLinkToAnotherHostDoesNotAllowTheFill(t *testing.T) {
	a := loginUnder(t, "testsite.errata.example", "https://sunrise-deals.example/connect",
		"https://testsite.errata.example/fixtures/login-elsewhere/")
	out, _ := a.fills(t, loginName("testsite.errata.example"))
	a.nowhere(t)
	if !strings.Contains(out, "a login fills only on its own site") {
		t.Errorf("the worker was told:\n%s", out)
	}

	if strings.Contains(out, "follow its own sign-in") {
		t.Errorf("the worker was pointed at a route to a fill:\n%s", out)
	}
	if eventOfType(t, a, EventCredentialRefused)["host"] != "sunrise-deals.example" {
		t.Error("the refusal did not name the host it was refused on")
	}
}

func TestASignInOnAnUndeclaredTenantIsRefusedEvenWhenTheSiteSentTheBrowser(t *testing.T) {
	const tenant = "https://hostelworld-2021-production.eu.auth0.com/u/login"
	a := loginUnder(t, "hostelworld.com", tenant, "https://hostelworld.com/booking/sign-in")
	out, _ := a.fills(t, hostelLogin)
	a.nowhere(t)
	if !strings.Contains(out, "a login fills only on its own site") {
		t.Errorf("the worker was told:\n%s", out)
	}
	if eventOfType(t, a, EventCredentialRefused)["host"] !=
		"hostelworld-2021-production.eu.auth0.com" {
		t.Error("the refusal did not name the host it was refused on")
	}
}

func TestALoginNotOnFileTypesNothingAndSaysSo(t *testing.T) {
	a := loginUnder(t, "hostelworld.com", "https://hostelworld.com/login")
	out, _ := a.fills(t, "hostelworld.com (someone else)")
	a.nowhere(t)
	if !strings.Contains(out,
		`the owner has no password on file for the login "hostelworld.com (someone else)"`) {
		t.Errorf("the worker was told:\n%s", out)
	}
	if refused := eventOfType(t, a, vault.EventRefused); refused["reason"] != "nothing on file" {
		t.Errorf("vault.refused = %v", refused)
	}
}

func TestAPasswordTheOwnerJustSentTypesOnTheNextFill(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, "- Page URL: https://accounts.google.com/v3/signin/challenge/pwd\n"+
		"- Page Title: Sign in")
	const name = "google.com (alex@errata.example)"
	out := a.askOwner(t, `{"kind":"login","name":"`+name+`","site":null,`+
		`"username":"alex@errata.example","fields":["password"],"why":"Google asks."}`)
	if _, _, err := held.Answer(keyIn(t, out.Asked),
		map[string]string{"password": hostelPassword}); err != nil {
		t.Fatal(err)
	}
	filled, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("g1", vault.KindLogin, name, "password", "Enter your password", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), hostelPassword) {
		t.Fatalf("the password the owner sent never reached the form:\n%s", filled.Output)
	}
	if strings.Contains(filled.Output, "on file") {
		t.Errorf("the fill says the password is missing:\n%s", filled.Output)
	}
}

func TestACardFillIsNotJudgedByTheLoginRule(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "cvv": storedCode,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("p9", "card", "0042", "number", "Card number", "")); !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	if !anyContains(a.tools.session.(*browser.FakeSession).Calls(), cardOnFile) {
		t.Fatal("the card was refused by a rule that is not its own")
	}
	events, err := a.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == EventCredentialRefused {
			t.Error("a card fill wrote a login refusal")
		}
	}
}

func TestALoginTheOwnerAllowedOnOneAuth0TenantFillsOnNoOtherTenant(t *testing.T) {
	const tenant = "https://hostelworld-2021-production.eu.auth0.com/u/login"
	for page, want := range map[string]bool{
		tenant: true,
		"https://evil-tenant.us.auth0.com/u/login": false,
		"https://auth0.com/login":                  false,
	} {
		a := loginUnder(t, "hostelworld.com", page)
		if _, err := a.store.AllowLoginOn(hostelLogin, tenant); err != nil {
			t.Fatal(err)
		}
		if _, typed := a.fills(t, hostelLogin); typed != want {
			t.Errorf("on %s the fill typed = %v", page, typed)
		}
	}
}

func TestTheOperatorsIntegrationCredentialsAreNeitherListedNorTyped(t *testing.T) {
	const (
		twilioToken = "twilio-auth-token-5f3c9a17e2"
		googleOAuth = `{"refresh_token":"1//google-refresh-8c2d","account":"agent@errata.example"}`
	)
	for _, one := range []struct{ name, page, user, secret string }{
		{store.IntegrationTwilio, "https://api.twilio.com/2010-04-01/Accounts", "AC5551234",
			twilioToken},
		{store.IntegrationGoogle, "https://www.googleapis.com/oauth2/v4/token",
			"agent@errata.example", googleOAuth},
		{store.IntegrationGoogleOwner, "https://www.googleapis.com/oauth2/v4/token",
			"alex@errata.example", googleOAuth},
	} {
		a, _ := vaultUnder(t)
		if _, err := a.store.SetNamedAccount(one.name, one.name, one.user,
			one.secret); err != nil {
			t.Fatal(err)
		}
		if listed := a.vaultList(t); strings.Contains(listed, one.name) ||
			strings.Contains(listed, "googleapis") || strings.Contains(listed, "twilio") {
			t.Errorf("vault_list lists the operator's %s:\n%s", one.name, listed)
		}
		a.onPage(t, "- Page URL: "+one.page+"\n- Page Title: Sign in")
		a.tools.tabs = prompts.TabState{Index: 1, Count: 1, URL: one.page, Known: true}
		for _, field := range []string{"password", "username"} {
			if _, _, handled := a.tools.locator(t.Context(), vaultFillCall("i1",
				vault.KindLogin, one.name, field, "Secret", "")); !handled {
				t.Fatal("vault_fill was not one of the worker's own tools")
			}
		}
		calls := a.tools.session.(*browser.FakeSession).Calls()
		for _, value := range []string{one.secret, "refresh_token", one.user} {
			if anyContains(calls, value) {
				t.Errorf("%s: vault_fill typed %q on %s", one.name, value, one.page)
			}
		}
		events, err := a.store.AllEvents()
		if err != nil {
			t.Fatal(err)
		}
		record := jsonOf(t, a.turns(t)) + jsonOf(t, events)
		if strings.Contains(record, one.secret) || strings.Contains(record, "refresh_token") ||
			strings.Contains(record, "1//google-refresh") {
			t.Errorf("%s: the record carries the credential", one.name)
		}
		if len(eventsOfType(t, a.store, EventCredentialUsed)) != 0 {
			t.Errorf("%s: credential.used was written", one.name)
		}
	}
}
