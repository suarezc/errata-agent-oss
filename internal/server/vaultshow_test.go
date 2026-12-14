package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const (
	shownPassword = "correct-horse-14"

	otherPassword = "second-horse-92"
)

func showLink(t *testing.T, c *client, kind, name string, fields []string) string {
	t.Helper()
	request, err := c.core.Vault.Request(vault.Ask{
		Kind: kind, Name: name, Fields: fields, Show: true,
		Why: "you asked what it is", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return askPathIn(t, request.Link("http://example.invalid"))
}

// revealed posts the page's reveal and returns the plain values it hands back.
func revealed(t *testing.T, c *client, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(RevealField+"=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := record(c.server, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the reveal answered %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func holdsPlain(t *testing.T, body, plain string, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(body, value) {
			t.Errorf("the page itself carries %q:\n%s", value, body)
		}
		if !strings.Contains(plain, `"`+value+`"`) {
			t.Errorf("the reveal does not hand back %q: %s", value, plain)
		}
	}
}

func shownEvents(t *testing.T, c *client) []store.Event {
	t.Helper()
	events, err := c.store.EventsOfType(vault.EventShown, 20)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func aLogin(t *testing.T, c *client, host, username, password string) {
	t.Helper()
	if _, err := c.store.SetNamedAccount(store.AccountName(host, username), host, username,
		password); err != nil {
		t.Fatal(err)
	}
}

func aCard(t *testing.T, c *client, number, expiry, code string) {
	t.Helper()
	fields := map[string]string{"number": number, "expiry": expiry, "brand": "Visa"}
	if code != "" {
		fields["cvv"] = code
	}
	var added store.VaultItem
	c.do(http.MethodPost, "/vault/items", map[string]any{
		"kind": "card", "name": "", "fields": fields,
	}, http.StatusOK, &added)
}

func wholeVault(t *testing.T, c *client) {
	t.Helper()
	aCard(t, c, "4111111111110042", "09/27", askedCVV)
	aLogin(t, c, "mail.example", "alex@example.com", shownPassword)
	var added store.VaultItem
	c.do(http.MethodPost, "/vault/items", map[string]any{
		"kind": "address", "name": "home",
		"fields": map[string]string{
			"line1": "29 Park Place", "city": "Brooklyn", "region": "NY",
		},
	}, http.StatusOK, &added)
	c.do(http.MethodPost, "/vault/items", map[string]any{
		"kind": "phone", "name": "mobile",
		"fields": map[string]string{"number": "+15551235451"},
	}, http.StatusOK, &added)
}

func TestAStoredPasswordIsMaskedOnTheLinkAndAnEyeShowsIt(t *testing.T) {
	c := newClient(t)
	aLogin(t, c, "mail.example", "alex@example.com", shownPassword)
	path := showLink(t, c, vault.KindLogin, "mail.example", nil)

	page := record(c.server, authless(http.MethodGet, path))
	if page.Code != http.StatusOK {
		t.Fatalf("the link answered %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"<h2>Passwords</h2>", "Password",
		"alex@example.com", "class=\"eye\"", "&#128065;",
		"<span class=\"held-value\" id=\"held-0-2\">••••••••</span>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not carry %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, RevealField) {
		t.Errorf("nothing on the page turns the mask off:\n%s", body)
	}
	plain := revealed(t, c, path)
	holdsPlain(t, body, plain, shownPassword)
	if !strings.Contains(plain, `"held-0-2":"`+shownPassword+`"`) {
		t.Errorf("the password is not handed back for its cell: %s", plain)
	}
	if strings.Contains(body, "<button type=\"submit\">") {
		t.Errorf("a link that asks for nothing offers a form:\n%s", body)
	}
	if !strings.Contains(body, "This link expires 30 minutes") {
		t.Errorf("the page does not say how long it lasts:\n%s", body)
	}
}

func TestOneShowLinkCarriesTheWholeVaultUnderCardsAndPasswords(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)
	aLogin(t, c, "bank.example", "alex", otherPassword)

	path := showLink(t, c, vault.KindCard, "0042", nil)
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	for _, want := range []string{
		"<h2>Cards</h2>", "<h2>Passwords</h2>", "<h2>Everything else on file</h2>",
		"0042 (Visa, exp 09/27)", "mail.example (alex@example.com)",
		"bank.example (alex)",
		"address · &#34;home&#34;", "phone · &#34;mobile&#34;",
		"Everything the agent holds for you is here",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not carry %q:\n%s", want, body)
		}
	}
	if eyes := strings.Count(body, "class=\"eye\""); eyes != 5 {
		t.Errorf("%d fields have an eye: the card's number and code, two passwords "+
			"and the phone number are the five secrets on file", eyes)
	}
	holdsPlain(t, body, revealed(t, c, path), "4111111111110042", askedCVV, shownPassword,
		otherPassword)
}

func TestEachLoginOnOneSiteShowsItsOwnPassword(t *testing.T) {
	c := newClient(t)
	aLogin(t, c, "mail.example", "alex@example.com", shownPassword)
	aLogin(t, c, "mail.example", "work@example.com", otherPassword)

	path := showLink(t, c, vault.KindLogin, "mail.example", nil)
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	holdsPlain(t, body, revealed(t, c, path), shownPassword, otherPassword)
}

func TestTheThingTheOwnerAskedAboutLeadsThePage(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)

	path := showLink(t, c, vault.KindLogin, "mail.example", nil)
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	if !strings.Contains(body, "<p class=\"what\">What you asked about</p>") {
		t.Errorf("nothing on the page marks what was asked about:\n%s", body)
	}
	if !strings.Contains(body, "class=\"card asked\"") {
		t.Errorf("the entry asked about is painted like the rest:\n%s", body)
	}
	passwords := strings.Index(body, "<h2>Passwords</h2>")
	cards := strings.Index(body, "<h2>Cards</h2>")
	if passwords < 0 || cards < 0 || passwords > cards {
		t.Errorf("the group asked about does not lead: passwords at %d, cards at %d",
			passwords, cards)
	}
	if strings.Count(body, "class=\"card asked\"") != 1 {
		t.Errorf("more than one entry is marked:\n%s", body)
	}
}

func TestAShowAskThatNamesNothingStillOpensTheWholeVault(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)

	path := showLink(t, c, vault.KindCard, "", nil)
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	if !strings.Contains(body, "<h1>Everything on file</h1>") {
		t.Errorf("the page does not say what it is:\n%s", body)
	}
	holdsPlain(t, body, revealed(t, c, path), shownPassword)
	for _, want := range []string{"<h2>Cards</h2>", "<h2>Passwords</h2>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not carry %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "class=\"card asked\"") {
		t.Errorf("an entry is marked as asked about when none was named:\n%s", body)
	}
}

func TestAKindTheVaultHasNoShapeForIsStillOnThePage(t *testing.T) {
	c := newClient(t)
	aLogin(t, c, "mail.example", "alex@example.com", shownPassword)
	if _, err := c.store.SetVaultItem("passport", "alex",
		map[string]string{"number": "X1234567"}); err != nil {
		t.Fatal(err)
	}

	path := showLink(t, c, vault.KindLogin, "mail.example", nil)
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	for _, want := range []string{"<h2>Everything else on file</h2>",
		"passport alex"} {
		if !strings.Contains(body, want) {
			t.Errorf("a kind the vault has no shape for was dropped, wanted %q:\n%s",
				want, body)
		}
	}
	holdsPlain(t, body, revealed(t, c, path), "X1234567")
}

func TestTheRecordOfShowingCarriesEveryKindAndNameAndNoValue(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)
	path := showLink(t, c, vault.KindLogin, "mail.example", nil)
	record(c.server, authless(http.MethodGet, path))

	shown := shownEvents(t, c)
	if len(shown) != 1 {
		t.Fatalf("%d vault.shown events were written", len(shown))
	}
	said := jsonText(t, shown[0])
	for _, gone := range []string{shownPassword, askedCVV, "4111111111110042",
		"15551235451", "29 Park Place"} {
		if strings.Contains(said, gone) {
			t.Errorf("the record carries %q: %s", gone, said)
		}
	}
	for _, want := range []string{"card", "0042", "login", "mail.example",
		"address", "home", "phone", "mobile", "password", "number", "cvv"} {
		if !strings.Contains(said, want) {
			t.Errorf("the record does not name %q: %s", want, said)
		}
	}
}

func TestALinkThatAsksForSomethingShowsOnlyThatUnlessItWasAskedToShow(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)

	request, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindCard, Name: "0042", Fields: []string{"cvv"},
		Why: "the checkout wants it", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := askPathIn(t, request.Link("http://example.invalid"))
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	for _, gone := range []string{"<h2>Cards</h2>", "<h2>Passwords</h2>",
		"<h2>Everything else on file</h2>", "class=\"eye\"", "4111", "09/27",
		shownPassword, "mail.example"} {
		if strings.Contains(body, gone) {
			t.Errorf("a link asking for the code shows %q:\n%s", gone, body)
		}
	}
	if len(shownEvents(t, c)) != 0 {
		t.Error("a link that shows nothing wrote a vault.shown event")
	}
}

func TestAShowLinkAlsoAsksForWhateverIsNotOnFileYet(t *testing.T) {
	c := newClient(t)
	aCard(t, c, "4111111111110042", "09/27", "")

	path := showLink(t, c, vault.KindCard, "0042", []string{"cvv"})
	body := record(c.server, authless(http.MethodGet, path)).Body.String()

	for _, want := range []string{"Security code", "type=\"password\"",
		"<button type=\"submit\">", "<h2>Cards</h2>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not carry %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "This link works once") {
		t.Errorf("a page with a form does not say the link is spent by it:\n%s", body)
	}
	holdsPlain(t, body, revealed(t, c, path), "4111111111110042")
	if _, found := c.core.Vault.ByKey(strings.TrimPrefix(path, vault.AskPath)); !found {
		t.Error("revealing the values spent the link's form")
	}
}

func TestAnEmptyVaultShowsNothingAndStillOpens(t *testing.T) {
	c := newClient(t)
	path := showLink(t, c, vault.KindCard, "0042", nil)
	page := record(c.server, authless(http.MethodGet, path))
	if page.Code != http.StatusOK {
		t.Fatalf("the link answered %d", page.Code)
	}
	body := page.Body.String()
	for _, gone := range []string{"<h2>Cards</h2>", "class=\"eye\"",
		"Everything the agent holds"} {
		if strings.Contains(body, gone) {
			t.Errorf("an empty vault rendered %q:\n%s", gone, body)
		}
	}
	if len(shownEvents(t, c)) != 0 {
		t.Error("showing nothing wrote a vault.shown event")
	}
}

func TestTheVaultListOnTheLanStillCarriesNoSecretAtAll(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)

	raw := c.raw(http.MethodGet, "/vault")
	for _, secret := range []string{shownPassword, "4111111111110042", askedCVV,
		"15551235451", `"plain"`} {
		if strings.Contains(raw, secret) {
			t.Errorf("the list carries %q: %s", secret, raw)
		}
	}
}

func TestTheRevealIsRecordedAndRefusedToAnotherSite(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)
	path := showLink(t, c, vault.KindLogin, "mail.example", nil)

	cross := httptest.NewRequest(http.MethodPost, path, strings.NewReader(RevealField+"=1"))
	cross.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := record(c.server, cross); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), shownPassword) {
		t.Errorf("a cross-site reveal = %d: %s", rec.Code, rec.Body.String())
	}

	revealed(t, c, path)
	events, err := c.store.EventsOfType(vault.EventRevealed, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("%d vault.revealed events were written", len(events))
	}
	if said := jsonText(t, events[0]); strings.Contains(said, shownPassword) || !strings.Contains(said, "mail.example") {
		t.Errorf("the reveal's record = %s", said)
	}

	asking, err := c.core.Vault.Request(vault.Ask{
		Kind: vault.KindCard, Name: "0042", Fields: []string{"cvv"},
		Why: "the checkout wants it", TaskID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatal(err)
	}
	form := askPathIn(t, asking.Link("http://example.invalid"))
	req := httptest.NewRequest(http.MethodPost, form, strings.NewReader(RevealField+"=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := record(c.server, req); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), askedCVV) {
		t.Errorf("a reveal on a link that shows nothing = %d: %s", rec.Code, rec.Body.String())
	}
}
