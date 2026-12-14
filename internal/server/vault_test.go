package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const askedCVV = "9427"

const vaultBrief = "reach the review page on the hostel checkout"

func vaultScript() []model.MockRule {
	return append(spawns("The hostel checkout", vaultBrief), []model.MockRule{

		{When: `<worker id=`, Unless: "The owner provided", Times: 1, Reply: ""},

		{When: "The owner provided", Times: 1,
			Call: model.Calls(schema.SteerTool, `{"worker":"{{worker}}","text":`+
				`"the code is on file now: go back to the security code field and type `+
				`it with vault_fill"}`)},
		{When: `"next_turn"`, Times: 1, Reply: "Passed it on."},

		{When: "the page accepted it", Unless: `name="dismiss"`, Times: 1, Call: tellCall(
			"The checkout is on the review page: the security code went in and the page accepted it.")},
		{When: "the page accepted it", Unless: `name="dismiss"`, Times: 1,
			Call: model.Calls(schema.DismissTool, `{"worker":"{{worker}}"}`)},
		{When: "the page accepted it", Times: 1, Reply: ""},

		{
			When: "<brief>\nThe hostel checkout", Unless: `name="browser_open"`, Times: 1,
			Call: model.Calls("browser_open",
				`{"url": "https://hostelworld.example/checkout", "why": "the checkout"}`),
		},
		{
			When: `name="browser_open"`, Unless: `name="request_from_owner"`, Times: 1,
			Call: model.Calls("request_from_owner", `{"kind":"card","name":"0042","site":null,"username":null,"also":null,`+
				`"fields":["cvv"],"why":"Hostelworld needs the security code for the Visa `+
				`ending 0042 to reach the review page","show":false}`),
		},

		{When: "security code field", Unless: `name="vault_fill"`, Times: 1,
			Call: model.Calls(schema.VaultFillTool,
				`{"kind":"card","name":"0042","field":"cvv","label":"Security code"}`)},
		{When: `name="vault_fill"`, Times: 1,
			Reply: "The checkout is on the review page: the security code went in and the page accepted it."},
	}...)
}

func TestTheRunAsksForOneThingAndTheOwnerGivesItAtALink(t *testing.T) {
	c := newClient(t, vaultScript()...)
	fake := browser.NewFake()
	c.core.Runner.Browser = fake

	if _, err := c.core.Vault.Put(vault.KindCard, "", map[string]string{
		"number": "4111111111110042", "expiry": "09/28", "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}

	task := c.ingest(vaultBrief)

	thread := c.waitFor(task.ID, "the worker to stand on the owner's code",
		func(th core.Thread) bool { return hiredOne(th, store.StepParked) })
	question := lastWorkerReport(t, thread)

	if thread.Task.Status != store.TaskOpen {
		t.Fatalf("span = %s while the code it is waiting on is unanswered",
			thread.Task.Status)
	}

	if !hasPayload(thread.Events, core.EventWorkerParked, `"chars"`) {
		t.Error("the question was never written down")
	}

	if !strings.HasPrefix(question, "Hostelworld needs the security code") {
		t.Errorf("the question opens with %q", firstLine(question))
	}
	if !strings.Contains(question, "The link works once and expires in 30 minutes.") {
		t.Errorf("the question does not say what the link is:\n%s", question)
	}

	step := hired(t, thread)
	if live, _ := step.Meta["liveView"].(string); live == "" {
		t.Fatal("the step has no live view, so this proves nothing")
	} else if strings.Contains(question, live) {
		t.Errorf("the question hands the browser over:\n%s", question)
	}
	if step.Status != store.StepParked {
		t.Errorf("the step is %s", step.Status)
	}

	path := askPathIn(t, question)

	if code := record(c.server, authless(http.MethodGet,
		vault.AskPath+strings.Repeat("a", 32))).Code; code != http.StatusNotFound {
		t.Errorf("a wrong key answered %d", code)
	}

	page := record(c.server, authless(http.MethodGet, path))
	if page.Code != http.StatusOK {
		t.Fatalf("the ask page answered %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"Your card ending 0042", "Security code",
		`type="password"`, "Stored on this machine in plain text"} {
		if !strings.Contains(body, want) {
			t.Errorf("the ask page does not say %q:\n%s", want, body)
		}
	}

	for _, gone := range []string{"Card number", "Expiry", "4111"} {
		if strings.Contains(body, gone) {
			t.Errorf("the ask page shows %q, and only the code was asked for:\n%s", gone, body)
		}
	}

	done := record(c.server, form(path, url.Values{"cvv": {askedCVV}}))
	if done.Code != http.StatusOK {
		t.Fatalf("saving answered %d: %s", done.Code, done.Body.String())
	}
	if strings.Contains(done.Body.String(), askedCVV) {
		t.Errorf("the page said the code back: %s", done.Body.String())
	}

	var finished store.Step
	waitUntil(t, func() bool {
		for _, th := range allThreads(t, c) {
			if th.Task.ID != task.ID {
				continue
			}
			for _, step := range th.Steps {
				spawned, _ := step.Meta[runner.MetaSpawned].(bool)
				if spawned && strings.Contains(step.Summary, "review page") {
					finished = step
					return true
				}
			}
		}
		return false
	})

	waitUntil(t, func() bool {
		for _, th := range allThreads(t, c) {
			for _, a := range th.Artifacts {
				if a.Kind == store.KindAnswer && strings.Contains(a.Body, "the review page") {
					return true
				}
			}
		}
		return false
	})

	if code := record(c.server, authless(http.MethodGet, path)).Code; code != http.StatusNotFound {
		t.Errorf("a used key answered %d", code)
	}

	thread = c.thread(task.ID)
	written := withoutKey(jsonText(t, thread), path)
	if strings.Contains(written, askedCVV) {
		t.Errorf("the task's record carries the code: %s", written)
	}
	turns := withoutKey(jsonText(t, c.turns("/steps/"+hired(t, thread).ID+"/turns")), path)
	if strings.Contains(turns, askedCVV) {
		t.Errorf("the log carries the code")
	}

	typed := withoutKey(jsonText(t, c.turns("/steps/"+finished.ID+"/turns")), path)
	if strings.Contains(typed, askedCVV) {
		t.Errorf("the log of the run that typed it carries the code")
	}
	for _, want := range []string{schema.VaultFillTool, `\"field\":\"cvv\"`} {
		if !strings.Contains(typed, want) {
			t.Errorf("the run's log does not say %q was typed:\n%s", want, typed)
		}
	}

	if !strings.Contains(written, vault.EventRequested) ||
		!strings.Contains(written, vault.EventFilled) {
		t.Errorf("the record does not say the owner was asked and answered")
	}

	if fields, _, _ := c.store.VaultFields(vault.KindCard, "0042"); fields["cvv"] != askedCVV {
		t.Error("the security code the owner gave is not on file")
	}
	if items, err := c.store.ListVaultItems(); err != nil || len(items) != 1 {
		t.Errorf("the owner's answer left %d cards on file: %+v (%v)", len(items), items, err)
	}

	waitUntilTrue(t, "the loop to let the worker go", func() bool {
		return eventTypes(c.thread(task.ID).Events)[core.EventWorkerDismissed]
	})
	waitUntilTrue(t, "the span to read as over once nothing was left standing", func() bool {
		return c.thread(task.ID).Task.Status == store.TaskClosed
	})
	c.core.Wait()
	if hired(t, c.thread(task.ID)).Status != store.StepDone {
		t.Errorf("the dismissed worker is %s", hired(t, c.thread(task.ID)).Status)
	}
}

func TestALinkThatSatTooLongIsNothing(t *testing.T) {
	c := newClient(t)
	clock := time.Now()
	c.core.Vault.Now = func() time.Time { return clock }
	request, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindCard, Name: "0042", Fields: []string{"cvv"},
		Why: "the checkout wants it", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := askPathIn(t, request.Link("http://example.invalid"))
	if code := record(c.server, authless(http.MethodGet, path)).Code; code != http.StatusOK {
		t.Fatalf("the fresh link answered %d", code)
	}
	clock = clock.Add(vault.Window + time.Second)
	if code := record(c.server, authless(http.MethodGet, path)).Code; code != http.StatusNotFound {
		t.Errorf("an expired link answered %d", code)
	}
	if code := record(c.server, form(path, url.Values{"cvv": {askedCVV}})).Code; code != http.StatusNotFound {
		t.Errorf("an expired link was saved to, answering %d", code)
	}
}

func TestTheVaultRoutesAnswerWithWhatIsThereAndNeverWithWhatItSays(t *testing.T) {
	c := newClient(t)
	var added store.VaultItem
	c.do(http.MethodPost, "/vault/items", map[string]any{
		"kind": "card", "name": "",

		"fields": map[string]string{
			"number": "4111111111110042", "expiry": "09/28", "brand": "Visa",
			"cvv": askedCVV,
		},
	}, http.StatusOK, &added)
	if added.Name != "0042" {
		t.Errorf("the card is on file as %q", added.Name)
	}
	if fields, _, _ := c.store.VaultFields("card", "0042"); fields["cvv"] != askedCVV {
		t.Fatal("the route did not store the security code")
	}

	var listed struct {
		Items []vault.View `json:"items"`
	}
	c.do(http.MethodGet, "/vault", nil, http.StatusOK, &listed)
	if len(listed.Items) != 1 || listed.Items[0].Line != "0042 (Visa, exp 09/28)" {
		t.Fatalf("the list is %+v", listed.Items)
	}
	raw := c.raw(http.MethodGet, "/vault")
	for _, secret := range []string{"4111111111110042", askedCVV} {
		if strings.Contains(raw, secret) {
			t.Errorf("the list carries %q: %s", secret, raw)
		}
	}

	if !strings.Contains(raw, `{"name":"cvv","label":"Security code","value":"•••"}`) {
		t.Errorf("the security code does not read back masked: %s", raw)
	}

	for _, want := range []string{`"kind":"card"`, `"one":"card"`, `"many":"Cards"`,
		`{"name":"cvv","label":"Security code","secret":true,"opaque":true,` +
			`"optional":true,"note":"Stored on this machine in plain text. With it, a copy ` +
			`of the vault is a usable card — use a virtual card with a limit."}`} {
		if !strings.Contains(raw, want) {
			t.Errorf("the shapes do not carry %s: %s", want, raw)
		}
	}

	var status map[string]any
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	held, _ := status["vault"].(map[string]any)
	items, _ := held["items"].(map[string]any)
	if items["card"] != float64(1) {
		t.Errorf("/status says the vault holds %v", held)
	}

	c.do(http.MethodDelete, "/vault/items/"+added.ID, nil, http.StatusOK, nil)
	c.do(http.MethodGet, "/vault", nil, http.StatusOK, &listed)
	if len(listed.Items) != 0 {
		t.Fatalf("the card is still there: %+v", listed.Items)
	}
}

func TestTheVaultItselfIsNotPublic(t *testing.T) {
	c := newClient(t)
	for _, path := range []string{"/vault", "/vault/items"} {
		if code := record(c.server, authless(http.MethodGet, path)).Code; code != http.StatusUnauthorized {
			t.Errorf("GET %s without a token answered %d", path, code)
		}
	}

	if code := record(c.server, authless(http.MethodGet, "/vault.html")).Code; code != http.StatusOK {
		t.Errorf("the vault page answered %d without a token", code)
	}
}

func lastWorkerReport(t *testing.T, thread core.Thread) string {
	t.Helper()
	for i := len(thread.Artifacts) - 1; i >= 0; i-- {
		a := thread.Artifacts[i]
		if a.Kind == store.KindDigest && a.StepID != nil {
			return a.Body
		}
	}
	t.Fatalf("no worker of %s wrote anything", thread.Task.ID)
	return ""
}

func lastAnswer(t *testing.T, thread core.Thread) string {
	t.Helper()
	for i := len(thread.Artifacts) - 1; i >= 0; i-- {
		if thread.Artifacts[i].Kind == store.KindAnswer {
			return thread.Artifacts[i].Body
		}
	}
	t.Fatalf("nothing was said to the owner on %s", thread.Task.ID)
	return ""
}

func firstLine(text string) string { return strings.SplitN(text, "\n", 2)[0] }

func askPathIn(t *testing.T, question string) string {
	t.Helper()
	at := strings.Index(question, vault.AskPath)
	if at < 0 {
		t.Fatalf("the question carries no link:\n%s", question)
	}
	return strings.Fields(question[at:])[0]
}

func withoutKey(text, path string) string {
	return strings.ReplaceAll(text, strings.TrimPrefix(path, vault.AskPath), "<key>")
}

func form(path string, values url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path,
		strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func jsonText(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTheOwnerSeesTheOtherSiteOnTheLinkAndTheLoginFillsThereOnceTheySayYes(t *testing.T) {
	c := newClient(t)
	const name = "google.com (alex@errata.example)"
	if _, err := c.store.SetNamedAccount(name, "accounts.google.com", "alex@errata.example",
		shownPassword); err != nil {
		t.Fatal(err)
	}
	request, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindLogin, Name: name, Also: "https://www.gmail.com/signin",
		Why: "Gmail signs in on gmail.com", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := askPathIn(t, request.Link("http://example.invalid"))
	page := record(c.server, authless(http.MethodGet, path)).Body.String()
	if !strings.Contains(page, "<b>gmail.com</b>") || !strings.Contains(page, "Allow it") {
		t.Fatalf("the link does not show the owner the other site:\n%s", page)
	}
	if code := record(c.server, form(path, url.Values{vault.AlsoField: {"yes"}})).Code; code != http.StatusOK {
		t.Fatalf("the yes answered %d", code)
	}
	login, found, err := c.store.NamedLogin(name)
	if err != nil || !found {
		t.Fatalf("no login named %q: %v", name, err)
	}
	if strings.Join(login.Also, ",") != "gmail.com" || login.Password != shownPassword {
		t.Errorf("after the yes the login = %+v", login)
	}
}

func TestTheOwnerSendsANewAddressAndTheEventNamesWhereItWent(t *testing.T) {
	c := newClient(t)
	request, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindAddress, Fields: []string{"line1", "city", "postal"},
		Why: "the checkout wants the card's billing address", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := askPathIn(t, request.Link("http://example.invalid"))
	page := record(c.server, form(path, url.Values{
		"line1": {"1 Main St"}, "city": {"Springfield"}, "postal": {"62701"}})).Body.String()
	if strings.Contains(page, "could not be saved") {
		t.Fatalf("the address was not saved:\n%s", page)
	}
	events, err := c.store.EventsOfType(vault.EventFilled, 5)
	if err != nil || len(events) != 1 {
		t.Fatalf("%d %s events: %v", len(events), vault.EventFilled, err)
	}
	if !strings.Contains(string(events[0].Payload), `"name":"1 Main St"`) {
		t.Errorf("the event does not name the address: %s", events[0].Payload)
	}
}

func TestTheOwnerSeesWhereASecretFillsAndEachHostTheyApprove(t *testing.T) {
	c := newClient(t)
	const name, number = "TSA Known Traveler Number", "TT8842193KX"
	request, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindSecret, Name: name, Site: "www.united.com", Fields: []string{"value"},
		Why: "United asks for your Known Traveler Number", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := askPathIn(t, request.Link("http://example.invalid"))
	page := record(c.server, authless(http.MethodGet, path)).Body.String()
	if !strings.Contains(page, "This secret fills on <b>united.com</b>.") ||
		!strings.Contains(page, `type="password"`) {
		t.Fatalf("the link does not show the owner where the secret fills:\n%s", page)
	}
	if code := record(c.server, form(path, url.Values{"value": {number}})).Code; code != http.StatusOK {
		t.Fatalf("the answer came back %d", code)
	}

	approve, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindSecret, Name: name, Also: "https://www.delta.com/checkin",
		Why: "Delta asks for it too", TaskID: "t1", StepID: "s2",
	})
	if err != nil {
		t.Fatal(err)
	}
	path = askPathIn(t, approve.Link("http://example.invalid"))
	page = record(c.server, authless(http.MethodGet, path)).Body.String()
	if !strings.Contains(page, "This secret will also fill on <b>delta.com</b>.") ||
		!strings.Contains(page, "Allow it") {
		t.Fatalf("the link does not show the owner the other host:\n%s", page)
	}
	if code := record(c.server, form(path, url.Values{vault.AlsoField: {"yes"}})).Code; code != http.StatusOK {
		t.Fatalf("the yes answered %d", code)
	}
	if _, found := c.core.Vault.ValueOn(vault.KindSecret, name, "value", "delta.com"); !found {
		t.Error("the secret does not fill on the host the owner approved")
	}
	events, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	approved := false
	for _, event := range events {
		if strings.Contains(string(event.Payload), number) {
			t.Errorf("an event carries the secret: %s", event.Payload)
		}
		if event.Type == vault.EventFilled && strings.Contains(string(event.Payload),
			`"also":"delta.com"`) {
			approved = true
		}
	}
	if !approved {
		t.Error("no event says the owner approved delta.com")
	}
}
