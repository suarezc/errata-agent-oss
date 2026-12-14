package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/home"
	"errata-agent/internal/store"
)

func homeKey(t *testing.T, c *client) string {
	t.Helper()
	key, err := home.Key(c.store)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestTheHomepageIsTheAccountsAndThePlacesTheAgentKnows(t *testing.T) {
	c := newClient(t)

	for _, account := range []struct{ host, username, secret string }{
		{"wanderlog.com", "alex@errata.example", "hunter2"},
		{"accounts.google.com", "errata.agent@example.com", "another-secret"},
	} {
		if _, err := c.store.SetNamedAccount(store.AccountName(account.host, account.username),
			account.host, account.username, account.secret); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.store.CreateStandingDocument(store.StandingInput{
		Title: "Japan, October", Brief: "two of us, no seafood",
	}); err != nil {
		t.Fatal(err)
	}

	page := c.raw(http.MethodGet, "/home/"+homeKey(t, c))
	for _, want := range []string{

		`<a href="https://wanderlog.com/">wanderlog.com</a>`,
		`as alex@errata.example`,

		`<a href="https://mail.google.com/">Gmail</a>`,
		`<a href="https://calendar.google.com/">Google Calendar</a>`,
		`as errata.agent@example.com`,

		"<li>Japan, October</li>",
		"Common links",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the homepage does not carry %q:\n%s", want, page)
		}
	}

	for _, never := range []string{"hunter2", "another-secret"} {
		if strings.Contains(page, never) {
			t.Errorf("the homepage carries a password:\n%s", page)
		}
	}

	if strings.Contains(page, "<script") {
		t.Errorf("the homepage runs JavaScript:\n%s", page)
	}
}

func TestEveryAccountOnAHostIsARowOfItsOwn(t *testing.T) {
	c := newClient(t)
	for _, account := range []struct{ host, username, secret string }{
		{"wanderlog.com", "alex@errata.example", "hunter2"},
		{"wanderlog.com", "ops@errata.example", "another-secret"},
	} {
		if _, err := c.store.SetNamedAccount(store.AccountName(account.host, account.username),
			account.host, account.username, account.secret); err != nil {
			t.Fatal(err)
		}
	}
	page := c.raw(http.MethodGet, "/home/"+homeKey(t, c))
	for _, want := range []string{"as alex@errata.example", "as ops@errata.example"} {
		if !strings.Contains(page, want) {
			t.Errorf("the homepage does not carry %q:\n%s", want, page)
		}
	}
	if got := strings.Count(page, `<a href="https://wanderlog.com/">`); got != 2 {
		t.Errorf("wanderlog.com is %d row(s), want one per account", got)
	}
}

func TestAWrongHomepageKeyIsNotThere(t *testing.T) {
	c := newClient(t)
	key := homeKey(t, c)
	rec := record(c.server, authless(http.MethodGet, "/home/"+strings.Repeat("0", len(key))))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a wrong key = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	right := record(c.server, authless(http.MethodGet, "/home/"+key))
	if right.Code != http.StatusOK {
		t.Errorf("the agent's own homepage = %d: %s", right.Code, right.Body.String())
	}

	if again := homeKey(t, c); again != key {
		t.Errorf("the homepage key changed from %s to %s", key, again)
	}
}

func TestTheHomepageForAPersonNeedsTheToken(t *testing.T) {
	c := newClient(t)
	if rec := record(c.server, authless(http.MethodGet, "/home")); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /home with no token = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if page := c.raw(http.MethodGet, "/home"); !strings.Contains(page, "Accounts") {
		t.Errorf("GET /home with the token is not the page:\n%s", page)
	}

	rec := record(c.server, authless(http.MethodGet, "/home?token="+testToken))
	if rec.Code != http.StatusOK {
		t.Errorf("GET /home?token= = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestTheOwnersCommonLinksArePutOnThePage(t *testing.T) {
	c := newClient(t)
	if page := c.raw(http.MethodGet, "/home/"+homeKey(t, c)); !strings.Contains(page, "None yet.") {
		t.Errorf("a server with no links on it says otherwise:\n%s", page)
	}

	var kept struct {
		Links []home.Link `json:"links"`
	}
	c.do(http.MethodPut, "/home/links", map[string]any{"links": []map[string]string{
		{"title": "The test site", "url": "https://testsite.errata.example/"},

		{"title": "", "url": "https://nowhere.example/"},
		{"title": "Nowhere", "url": ""},
	}}, http.StatusOK, &kept)
	if len(kept.Links) != 1 || kept.Links[0].Title != "The test site" {
		t.Fatalf("the links kept are %+v", kept.Links)
	}

	page := c.raw(http.MethodGet, "/home/"+homeKey(t, c))
	if !strings.Contains(page, `<a href="https://testsite.errata.example/">The test site</a>`) {
		t.Errorf("the owner's link is not on the page:\n%s", page)
	}

	if rec := record(c.server, authless(http.MethodPut, "/home/links")); rec.Code != http.StatusUnauthorized {
		t.Errorf("PUT /home/links with no token = %d, want 401", rec.Code)
	}
}

func TestStatusSaysWhereTheHomepageIs(t *testing.T) {
	t.Setenv(EnvHost, "0.0.0.0")
	c := newClient(t)
	var status struct {
		Home struct {
			URL string `json:"url"`
		} `json:"home"`
	}
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	if !strings.HasSuffix(status.Home.URL, "/home/"+homeKey(t, c)) {
		t.Errorf("status.home.url = %q", status.Home.URL)
	}
	if strings.Contains(status.Home.URL, "127.0.0.1") {
		t.Errorf("status.home.url is loopback (%q) — the browser that opens it is "+
			"not on this box", status.Home.URL)
	}

	c.do(http.MethodPut, "/channels/twilio/whatsapp/settings",
		map[string]any{"publicUrl": "https://words-words.trycloudflare.com"},
		http.StatusOK, nil)
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	if !strings.HasPrefix(status.Home.URL, "https://words-words.trycloudflare.com/home/") {
		t.Errorf("status.home.url = %q, want the public address", status.Home.URL)
	}
}
