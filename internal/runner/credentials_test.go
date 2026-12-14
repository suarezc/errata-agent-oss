package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

type accountTools struct {
	tools *browserTools
	store *store.Store
	task  store.Task
	log   string
	dir   string
}

func accountsUnder(t *testing.T) *accountTools {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	task, err := db.CreateTask("Finish the trip in Wanderlog.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Sign in and finish the trip",
		Brief: "sign in to wanderlog and add the notes",
	})
	if err != nil {
		t.Fatal(err)
	}
	log := turnlog.StepPath(task.ID, step.ID)
	runner := &Runner{Store: db}
	secrets := runner.secretsFor(step.ID)
	caller := &Caller{Store: db, LogPath: log, Secrets: secrets}
	return &accountTools{
		store: db, log: log, dir: dir, task: task,
		tools: &browserTools{
			runner: runner, caller: caller, secrets: secrets,
			eventIDs: ids(task.ID, step.ID), task: task, step: step,
		},
	}
}

func (a *accountTools) onPage(t *testing.T, snapshot string) {
	t.Helper()
	fake := browser.NewFake()
	fake.Snapshots = []string{snapshot}
	session, err := fake.Open(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { toolbox.Close() })
	a.tools.session, a.tools.toolbox = session, toolbox
}

func (a *accountTools) call(t *testing.T, name, arguments string) toolOutput {
	t.Helper()
	out, handled := a.tools.credentials(t.Context(), model.FunctionCall{
		ID: "c1", Name: name, Arguments: json.RawMessage(arguments),
	})
	if !handled {
		t.Fatalf("%s was not one of the account functions", name)
	}
	return out
}

func (a *accountTools) turns(t *testing.T) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(a.dir, a.log)
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func TestTheVaultListLeavesOutTheProvidersOwnCredentials(t *testing.T) {
	a, _ := vaultUnder(t)
	if _, err := a.store.SetProviderKey(model.ProviderCodexOAuth, "the ChatGPT plan",
		`{"access_token":"secret"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.SetNamedAccount("wanderlog (alex@example.com)", "wanderlog",
		"alex@example.com", "hunter2!"); err != nil {
		t.Fatal(err)
	}
	out := a.vaultList(t)
	if !strings.Contains(out, "wanderlog") || !strings.Contains(out, "alex@example.com") {
		t.Errorf("the site on file is not in the list:\n%s", out)
	}
	if strings.Contains(out, model.ProviderCodexOAuth) || strings.Contains(out, "hunter2!") {
		t.Errorf("the list offers a provider's credential or a password:\n%s", out)
	}

	line := prompts.AccountsLine(accounts(a.store))
	if !strings.Contains(line, "wanderlog (alex@example.com)") ||
		strings.Contains(line, model.ProviderCodexOAuth) {
		t.Errorf("accounts line = %q", line)
	}
	if strings.Contains(line, "hunter2!") {
		t.Errorf("the accounts line carries the password: %q", line)
	}
}

func TestAnAccountTheWorkerMakesGoesOnFileWithoutItsValue(t *testing.T) {
	a := accountsUnder(t)
	const password = "correct horse battery"
	out := a.call(t, schema.CredentialsStoreTool,
		`{"name":"atomtickets (agent login)","site":"atomtickets","username":"agent@example.com","password":"`+password+`"}`)
	if !strings.Contains(out.Output, "atomtickets (agent login)") {
		t.Errorf("output = %q", out.Output)
	}
	login, found, err := a.store.NamedLogin("atomtickets (agent login)")
	if err != nil || !found || login.Password != password || login.Host != "atomtickets" {
		t.Fatalf("LoginFor = %+v, %v, %v", login, found, err)
	}

	turns := a.turns(t)
	if len(turns) != 1 {
		t.Fatalf("turns = %+v", turns)
	}
	if strings.Contains(turns[0].ToolInput, password) {
		t.Errorf("the turn line carries the password: %q", turns[0].ToolInput)
	}
	if !strings.Contains(turns[0].ToolInput, "agent@example.com") ||
		!strings.Contains(turns[0].ToolInput, "not recorded") {
		t.Errorf("tool input = %q", turns[0].ToolInput)
	}

	stored := eventsOfType(t, a.store, EventCredentialStored)
	if len(stored) != 1 {
		t.Fatalf("credential.stored events = %d", len(stored))
	}
	if strings.Contains(string(stored[0].Payload), password) {
		t.Errorf("the event carries the password: %s", stored[0].Payload)
	}
}

func eventsOfType(t *testing.T, db *store.Store, want string) []store.Event {
	t.Helper()
	all, err := db.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	out := []store.Event{}
	for _, event := range all {
		if event.Type == want {
			out = append(out, event)
		}
	}
	return out
}

func TestAnAccountWithNoSiteGoesOnFileUnderThePageItWasMadeOn(t *testing.T) {
	a := accountsUnder(t)
	a.onPage(t, `- Page URL: https://accounts.google.com/signup/v2/createaccount?flowName=x
- Page Title: Create your Google Account
- Page Snapshot:
`+"```yaml"+`
- generic [ref=e1]:
  - heading "Create your Google Account" [level=1] [ref=e2]
`+"```")

	out := a.call(t, schema.CredentialsStoreTool,
		`{"name":"Google (erratabot)","site":null,"username":"errata.agent@example.com","password":"hunter2!"}`)
	if !strings.Contains(out.Output, "accounts.google.com") {
		t.Errorf("the answer does not say what it filed the account under:\n%s", out.Output)
	}
	login, found, err := a.store.NamedLogin("Google (erratabot)")
	if err != nil || !found {
		t.Fatalf("nothing on file for the page's own host (found=%v, err=%v)", found, err)
	}
	if login.Host != "accounts.google.com" || login.Username != "errata.agent@example.com" ||
		login.Password != "hunter2!" {
		t.Errorf("login = %+v", login)
	}

	turns := a.turns(t)
	if len(turns) != 1 || !strings.Contains(turns[0].ToolInput, "accounts.google.com") {
		t.Fatalf("the turn line = %+v", turns)
	}
	if strings.Contains(turns[0].ToolInput, "hunter2!") {
		t.Errorf("the turn line carries the password: %q", turns[0].ToolInput)
	}
}

func TestAnAccountWithNoSiteAndNoPageIsRefused(t *testing.T) {
	a := accountsUnder(t)
	out := a.call(t, schema.CredentialsStoreTool,
		`{"site":null,"username":"someone@example.com","password":"hunter2!"}`)
	if !strings.Contains(out.Output, ReasonNoSiteNamed) {
		t.Errorf("output = %q", out.Output)
	}
	if accounts := accounts(a.store); len(accounts) != 0 {
		t.Errorf("something went on file anyway: %+v", accounts)
	}
}

func TestALoginIsDeletedByItsNameAndTheRecordKeepsWhichOne(t *testing.T) {
	a := accountsUnder(t)
	const name = "wanderlog.com (alex@example.com)"
	account, err := a.store.SetNamedAccount(name, "wanderlog.com", "alex@example.com",
		"hunter2!")
	if err != nil {
		t.Fatal(err)
	}
	out := a.call(t, schema.CredentialsDeleteTool, `{"name":"`+name+`"}`)
	if !strings.HasPrefix(out.Output, `{"status":"ok"`) {
		t.Fatalf("credentials_delete answered:\n%s", out.Output)
	}
	if _, found, _ := a.store.NamedLogin(name); found {
		t.Error("the login is still on file")
	}
	deleted := eventOfType(t, a, EventCredentialDeleted)
	if deleted["account"] != account.ID || deleted["name"] != name {
		t.Errorf("credential.deleted = %v", deleted)
	}
	again := a.call(t, schema.CredentialsDeleteTool, `{"name":"`+name+`"}`)
	if !strings.Contains(again.Output, "not_found") {
		t.Errorf("a second delete answered:\n%s", again.Output)
	}
}

func TestStoringALoginDropsASiteItFilledOnAndAddsNoneTheOwnerHasNotAllowed(t *testing.T) {
	a, _ := vaultUnder(t)
	const name = "google.com (alex@errata.example)"
	if _, err := a.store.SetNamedAccount(name, "accounts.google.com", "alex@errata.example",
		"pw"); err != nil {
		t.Fatal(err)
	}
	for _, site := range []string{"gmail.com", "youtube.com"} {
		if _, err := a.store.AllowLoginOn(name, site); err != nil {
			t.Fatal(err)
		}
	}
	store := func(also string) string {
		return a.call(t, schema.CredentialsStoreTool, `{"name":"`+name+
			`","site":"accounts.google.com","username":"alex@errata.example","password":"pw",`+
			`"also":`+also+`}`).Output
	}

	if out := store(`["gmail.com","sunrise-deals.example"]`); !strings.Contains(out,
		ReasonSiteNotAllowed) {
		t.Errorf("a site the owner never allowed was kept:\n%s", out)
	}
	if login, _, _ := a.store.NamedLogin(name); strings.Join(login.Also, ",") != "gmail.com,youtube.com" {
		t.Errorf("a refused store changed the sites: %v", login.Also)
	}

	store(`["https://www.gmail.com/"]`)
	if login, _, _ := a.store.NamedLogin(name); strings.Join(login.Also, ",") != "gmail.com" {
		t.Errorf("after dropping youtube.com the sites are %v", login.Also)
	}

	store(`null`)
	if login, _, _ := a.store.NamedLogin(name); strings.Join(login.Also, ",") != "gmail.com" {
		t.Errorf("a store with no also changed the sites to %v", login.Also)
	}
	listed := a.vaultList(t)
	if !strings.Contains(listed, "fills on google.com, gmail.com") {
		t.Errorf("the list does not show the site the login also fills on:\n%s", listed)
	}
}

func TestTheServersOwnCredentialsAreNeitherStoredOverNorDeleted(t *testing.T) {
	for _, name := range []string{store.IntegrationTwilio, store.IntegrationGoogle,
		store.IntegrationGoogleOwner} {
		a := accountsUnder(t)
		a.onPage(t, "- Page URL: https://api.twilio.com/console\n- Page Title: Console")
		const secret = "operator-secret-77d1e0"
		kept, err := a.store.SetNamedAccount(name, name, "AC5551234", secret)
		if err != nil {
			t.Fatal(err)
		}
		unchanged := func(after string) {
			t.Helper()
			login, found, err := a.store.NamedLogin(name)
			if err != nil || !found || login.ID != kept.ID || login.Password != secret ||
				login.Username != "AC5551234" || login.Host != kept.Host {
				t.Errorf("%s after %s: %+v, %v, %v", name, after, login, found, err)
			}
		}

		stored := a.call(t, schema.CredentialsStoreTool, `{"name":"`+name+
			`","site":null,"username":"someone@example.com","password":"replaced!","also":null}`)
		if !strings.Contains(stored.Output, `"status":"refused"`) ||
			!strings.Contains(stored.Output, ReasonNameReserved) {
			t.Errorf("credentials_store on %s answered:\n%s", name, stored.Output)
		}
		unchanged("credentials_store")

		for _, key := range []string{name, kept.ID} {
			deleted := a.call(t, schema.CredentialsDeleteTool, `{"name":"`+key+`"}`)
			if !strings.Contains(deleted.Output, `"status":"refused"`) ||
				!strings.Contains(deleted.Output, ReasonNameReserved) {
				t.Errorf("credentials_delete on %s answered:\n%s", key, deleted.Output)
			}
			unchanged("credentials_delete " + key)
		}
		for _, kind := range []string{EventCredentialStored, EventCredentialDeleted} {
			if written := eventsOfType(t, a.store, kind); len(written) != 0 {
				t.Errorf("%s: %s was written: %+v", name, kind, written)
			}
		}
	}
}
