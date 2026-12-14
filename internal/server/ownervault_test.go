package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/owner"
	"errata-agent/internal/vault"
)

const ownerVaultPath = owner.Path + owner.VaultPart

func TestTheOwnersVaultPageCarriesEveryGroupWithTheSecretsMasked(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)

	page := c.page(ownerVaultPath)
	if page.Code != http.StatusOK {
		t.Fatalf("the owner's vault page answered %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{
		"<h1>Your vault</h1>",
		"<h2>" + CardsGroup + "</h2>",
		"<h2>" + PasswordsGroup + "</h2>",
		"<h2>" + RestGroup + "</h2>",
		"alex@example.com",
		"29 Park Place",
		"class=\"eye\"",
		"data-plain=\"" + shownPassword + "\"",
		"eye.dataset.plain",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the owner's vault page does not carry %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{shownPassword + "<", askedCVV + "<", "4111111111110042<"} {
		if strings.Contains(body, gone) {
			t.Errorf("a value is on the page unmasked: %q", gone)
		}
	}
	if strings.Contains(body, "expires") {
		t.Errorf("the owner's own page says it expires:\n%s", body)
	}
}

func TestTheOwnersVaultPageNeedsASession(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)
	key := ownerKey(t, c)

	shut := record(c.server, authless(http.MethodGet, ownerVaultPath))
	if shut.Code != http.StatusUnauthorized {
		t.Errorf("the vault page with no session = %d: %s", shut.Code, shut.Body.String())
	}
	if !strings.Contains(shut.Body.String(), "<h1>Sign in</h1>") {
		t.Errorf("the vault page with no session is not the form: %s", shut.Body.String())
	}
	if strings.Contains(shut.Body.String(), shownPassword) {
		t.Errorf("the form carried a password: %s", shut.Body.String())
	}
	keyed := record(c.server, authless(http.MethodGet,
		owner.Under+strings.Repeat("0", len(key))+owner.VaultPart))
	if keyed.Code == http.StatusOK {
		t.Errorf("a keyed vault address still serves: %s", keyed.Body.String())
	}
	if right := c.page(ownerVaultPath); right.Code != http.StatusOK {
		t.Errorf("the vault page with a session = %d: %s", right.Code, right.Body.String())
	}
	if again := ownerKey(t, c); again != key {
		t.Errorf("the owner's secret changed from %s to %s", key, again)
	}
}

func TestTheOwnersPageLinksToTheirVault(t *testing.T) {
	c := newClient(t)
	body := c.page(owner.Path).Body.String()
	if !strings.Contains(body, "href=\""+ownerVaultPath+"\"") {
		t.Errorf("the owner's page does not link to their vault:\n%s", body)
	}
	back := c.page(ownerVaultPath).Body.String()
	if !strings.Contains(back, "href=\""+owner.Path+"\">← Your page") {
		t.Errorf("the vault page does not link back:\n%s", back)
	}
}

func TestReadingTheOwnersVaultPageWritesDownNamesAndNoValue(t *testing.T) {
	c := newClient(t)
	wholeVault(t, c)
	c.page(ownerVaultPath)

	events := shownEvents(t, c)
	if len(events) != 1 {
		t.Fatalf("the render wrote %d %s events", len(events), vault.EventShown)
	}
	written := string(events[0].Payload)
	for _, want := range []string{vault.KindCard, vault.KindLogin, "mail.example",
		"0042", "password", "cvv", ownerVaultWhere} {
		if !strings.Contains(written, want) {
			t.Errorf("the record does not name %q: %s", want, written)
		}
	}
	for _, never := range []string{shownPassword, askedCVV, "4111111111110042",
		"29 Park Place", "+15551235451"} {
		if strings.Contains(written, never) {
			t.Errorf("the record carries a value, %q: %s", never, written)
		}
	}
}

func TestAnEmptyVaultStillHasAPageForTheOwner(t *testing.T) {
	c := newClient(t)
	page := c.page(ownerVaultPath)
	if page.Code != http.StatusOK {
		t.Fatalf("an empty vault answered %d: %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "holds nothing for you yet") {
		t.Errorf("the page does not say the vault is empty:\n%s", page.Body.String())
	}
	if events := shownEvents(t, c); len(events) != 0 {
		t.Errorf("an empty page wrote %d %s events", len(events), vault.EventShown)
	}
}
