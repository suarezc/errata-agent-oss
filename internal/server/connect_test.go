package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/google"
)

func googleTokens(t *testing.T, account string) *httptest.Server {
	t.Helper()
	claims, _ := json.Marshal(map[string]string{"email": account})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access-1", "refresh_token": googleRefresh, "expires_in": 3600,
			"scope": "openid email " + google.ScopeCalendarReadonly + " " +
				google.ScopeCalendarEvents,
			"id_token": "eyJhbGciOiJub25lIn0." +
				base64.RawURLEncoding.EncodeToString(claims) + ".sig",
		})
	}))
	t.Cleanup(server.Close)
	return server
}

func consentWaiting(t *testing.T, c *client, tokens string) google.Consent {
	t.Helper()
	client := strings.Replace(googleClientJSON, "https://oauth2.googleapis.com/token", tokens, 1)
	if err := os.WriteFile(filepath.Join(c.dir, google.DefaultClientFile),
		[]byte(client), 0o600); err != nil {
		t.Fatal(err)
	}
	oauth, _, err := google.ReadOAuthClient(filepath.Join(c.dir, google.DefaultClientFile))
	if err != nil {
		t.Fatal(err)
	}
	consent, err := google.Begin(c.store, oauth, google.Owner, "https://agent.example",
		[]string{google.ScopeOpenID, google.ScopeEmail, google.ScopeCalendarEvents}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return consent
}

func callback(c *client, values url.Values) *httptest.ResponseRecorder {
	return record(c.server, authless(http.MethodGet, google.CallbackPath+"?"+values.Encode()))
}

func TestTheCallbackStoresTheOwnersGrantAndTellsTheAgent(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t)
	consent := consentWaiting(t, c, googleTokens(t, "alex.rivera@example.com").URL)

	page := callback(c, url.Values{"state": {consent.State}, "code": {"the-code"}})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "alex.rivera@example.com") {
		t.Fatalf("the callback answered %d:\n%s", page.Code, page.Body)
	}
	if strings.Contains(page.Body.String(), googleRefresh) {
		t.Fatal("the page shows the refresh token")
	}
	credential, found := google.Stored(c.store, google.Owner)
	if !found || credential.RefreshToken != googleRefresh ||
		credential.Account != "alex.rivera@example.com" {
		t.Fatalf("the owner's credential = %+v, %v", credential, found)
	}
	if _, pending := google.PendingConsent(c.store, google.Owner); pending {
		t.Error("the consent is still waiting after it was answered")
	}
	events, err := c.store.EventsOfType(EventGoogleConnected, 5)
	if err != nil || len(events) != 1 {
		t.Fatalf("google.connected = %v, %v", events, err)
	}
	if raw := string(events[0].Payload); !strings.Contains(raw, `"calendar"`) ||
		strings.Contains(raw, googleRefresh) {
		t.Errorf("google.connected = %s", raw)
	}

	again := callback(c, url.Values{"state": {consent.State}, "code": {"the-code"}})
	if again.Code != http.StatusNotFound {
		t.Errorf("the same link answered twice: %d", again.Code)
	}
}

func TestARefusedConsentStoresNothingAndEndsTheLink(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t)
	consent := consentWaiting(t, c, googleTokens(t, "alex.rivera@example.com").URL)

	page := callback(c, url.Values{"state": {consent.State}, "error": {"access_denied"}})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Not connected") {
		t.Fatalf("the callback answered %d:\n%s", page.Code, page.Body)
	}
	if _, found := google.Stored(c.store, google.Owner); found {
		t.Error("a refused consent stored a credential")
	}
	if _, pending := google.PendingConsent(c.store, google.Owner); pending {
		t.Error("a refused consent is still waiting")
	}
	if events, _ := c.store.EventsOfType(EventGoogleRefused, 5); len(events) != 1 {
		t.Errorf("google.refused = %v", events)
	}
}

func TestACallbackWithAStateNobodyStartedIsNothing(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t)
	consentWaiting(t, c, googleTokens(t, "alex.rivera@example.com").URL)

	page := callback(c, url.Values{"state": {"forged"}, "code": {"the-code"}})
	if page.Code != http.StatusNotFound {
		t.Errorf("a forged state answered %d", page.Code)
	}
	if _, found := google.Stored(c.store, google.Owner); found {
		t.Error("a forged state stored a credential")
	}
	if _, pending := google.PendingConsent(c.store, google.Owner); !pending {
		t.Error("a forged state ended the real consent")
	}
}
