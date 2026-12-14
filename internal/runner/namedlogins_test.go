package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts/schema"
)

const (
	agentPassword = "agent-pw-7781!"
	ownerPassword = "owner-pw-3302!"
)

func (a *accountTools) fillPassword(t *testing.T, name string) string {
	t.Helper()
	out, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("f1", "login", name, "password", "Password", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	return out.Output
}

func TestTwoLoginsOnOneSiteEachFillTheirOwnPassword(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, "- Page URL: https://wanderlog.com/login\n- Page Title: Sign in")
	for _, login := range []struct{ name, user, password string }{
		{"wanderlog.com (agent login)", "agent@errata.example", agentPassword},
		{"wanderlog.com (Alex)", "alex@example.com", ownerPassword},
	} {
		raw, _ := json.Marshal(map[string]any{"name": login.name, "site": nil,
			"username": login.user, "password": login.password})
		if out := a.call(t, schema.CredentialsStoreTool, string(raw)); !strings.Contains(
			out.Output, `"status":"ok"`) {
			t.Fatalf("store %s: %s", login.name, out.Output)
		}
	}

	listed := a.vaultList(t)
	for _, name := range []string{"wanderlog.com (agent login)", "wanderlog.com (Alex)"} {
		if !strings.Contains(listed, name) {
			t.Errorf("the list does not name %q:\n%s", name, listed)
		}
	}

	a.fillPassword(t, "wanderlog.com (Alex)")
	calls := a.tools.session.(*browser.FakeSession).Calls()
	if !anyContains(calls, ownerPassword) || anyContains(calls, agentPassword) {
		t.Errorf("the owner's login did not type the owner's password alone")
	}
}

func TestStoringUnderANameOnFileRewritesThatLoginAlone(t *testing.T) {
	a := accountsUnder(t)
	a.onPage(t, "- Page URL: https://wanderlog.com/login\n- Page Title: Sign in")
	for _, args := range []string{
		`{"name":"wanderlog.com (agent login)","site":null,"username":"agent@errata.example","password":"first"}`,
		`{"name":"wanderlog.com (Alex)","site":null,"username":"alex@example.com","password":"theirs"}`,
		`{"name":"wanderlog.com (agent login)","site":null,"username":"agent@errata.example","password":"second"}`,
	} {
		a.call(t, schema.CredentialsStoreTool, args)
	}
	accounts, err := a.store.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %+v", accounts)
	}
	agent, _, _ := a.store.NamedLogin("wanderlog.com (agent login)")
	owner, _, _ := a.store.NamedLogin("wanderlog.com (Alex)")
	if agent.Password != "second" || owner.Password != "theirs" {
		t.Errorf("agent = %q, owner = %q", agent.Password, owner.Password)
	}
}

func TestALoginWithNoNameIsRefused(t *testing.T) {
	a := accountsUnder(t)
	a.onPage(t, "- Page URL: https://wanderlog.com/login\n- Page Title: Sign in")
	out := a.call(t, schema.CredentialsStoreTool,
		`{"name":"","site":null,"username":"agent@errata.example","password":"pw"}`)
	if !strings.Contains(out.Output, schema.ReasonNothingGiven) {
		t.Errorf("output = %s", out.Output)
	}
	if accounts, _ := a.store.ListAccounts(); len(accounts) != 0 {
		t.Errorf("accounts = %+v", accounts)
	}
}

func TestALoginFillsByNameOnlyOnItsOwnSite(t *testing.T) {
	a, _ := vaultUnder(t)
	a.onPage(t, "- Page URL: https://sunrise-deals.example/connect\n- Page Title: Sign in")
	if _, err := a.store.SetNamedAccount("hostelworld.com (Alex)", "hostelworld.com",
		"alex@errata.example", hostelPassword); err != nil {
		t.Fatal(err)
	}
	out := a.fillPassword(t, "hostelworld.com (Alex)")
	if !strings.Contains(out, "a login fills only on its own site") ||
		!strings.Contains(out, "hostelworld.com") {
		t.Errorf("the fill was not refused for the login's site:\n%s", out)
	}
	a.nowhere(t)
}

func TestALoginAskedOfTheOwnerTakesItsSiteFromThePage(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, "- Page URL: https://www.wanderlog.com/login\n- Page Title: Sign in")
	out := a.askOwner(t, `{"kind":"login","name":"wanderlog.com (Alex)","site":null,`+
		`"fields":["username","password"],"why":"Wanderlog asks for your login."}`)
	if out.Asked == "" {
		t.Fatalf("nothing was put to the owner:\n%s", out.Output)
	}
	request, found := held.Waiting(a.tools.step.ID)
	if !found || request.Site != "wanderlog.com" ||
		strings.Join(request.Fields, ",") != "username,password" {
		t.Fatalf("request = %+v", request)
	}
	if _, _, err := held.Answer(keyIn(t, out.Asked),
		map[string]string{"username": "alex@example.com", "password": ownerPassword}); err != nil {
		t.Fatal(err)
	}
	login, found, err := a.store.NamedLogin("wanderlog.com (Alex)")
	if err != nil || !found || login.Host != "wanderlog.com" ||
		login.Username != "alex@example.com" || login.Password != ownerPassword {
		t.Errorf("login = %+v, %v, %v", login, found, err)
	}
}

func TestALoginAskedWithNoPageAndNoSiteIsRefused(t *testing.T) {
	a, _ := vaultUnder(t)
	out := a.askOwner(t, `{"kind":"login","name":"wanderlog.com (Alex)","site":null,`+
		`"fields":["password"],"why":"x"}`)
	if out.Asked != "" || !strings.Contains(out.Output, schema.StatusRefused) {
		t.Errorf("output = %s", out.Output)
	}
}

func TestALoginAskedForItsPasswordAloneGoesOnFileWithTheUsernameTheAgentGave(t *testing.T) {
	a, held := vaultUnder(t)
	a.onPage(t, "- Page URL: https://accounts.google.com/signin\n- Page Title: Sign in")
	out := a.askOwner(t, `{"kind":"login","name":"accounts.google.com (alex@errata.example)",`+
		`"site":null,"username":"alex@errata.example","fields":["password"],`+
		`"why":"Google asks for your password."}`)
	request, found := held.Waiting(a.tools.step.ID)
	if out.Asked == "" || !found || strings.Join(request.Fields, ",") != "password" {
		t.Fatalf("request = %+v\n%s", request, out.Output)
	}
	if _, _, err := held.Answer(keyIn(t, out.Asked),
		map[string]string{"password": ownerPassword}); err != nil {
		t.Fatal(err)
	}
	login, found, err := a.store.NamedLogin("accounts.google.com (alex@errata.example)")
	if err != nil || !found || login.Host != "accounts.google.com" ||
		login.Username != "alex@errata.example" || login.Password != ownerPassword {
		t.Errorf("login = %+v, %v, %v", login, found, err)
	}
}
