package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func deviceAuthHost(t *testing.T, account string) string {
	t.Helper()
	polls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/deviceauth/usercode", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(
			`{"device_auth_id":"dev-1","user_code":"WXYZ-1234","interval":"1","expires_in":"900"}`))
	})
	mux.HandleFunc("POST /api/accounts/deviceauth/token", func(w http.ResponseWriter, _ *http.Request) {
		polls++
		if polls < 2 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"authorization_code":"code-1","code_verifier":"verifier-1"}`))
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		claims, _ := json.Marshal(map[string]any{"chatgpt_account_id": account})
		idToken := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-1",
			"refresh_token": "refresh-1",
			"id_token":      idToken,
			"expires_in":    3600,
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func TestLoginStoresTheSignInAndLogoutRemovesIt(t *testing.T) {
	for _, name := range []string{
		model.EnvProvider, model.EnvCodexOAuth, model.EnvCodexOAuthToken,
		model.EnvOpenAIKey, model.EnvOpenRouterKey, model.EnvOpenAIBaseURL,
	} {
		t.Setenv(name, "")
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	registry := model.NewRegistry(vaultOver(db))
	if registry.SignedIn() || registry.Selected() != model.ProviderMock {
		t.Fatalf("signedIn = %v, provider = %q before a login",
			registry.SignedIn(), registry.Selected())
	}

	var printed strings.Builder
	waits := 0
	account, err := RunLogin(context.Background(), db, LoginOptions{
		Issuer: deviceAuthHost(t, "acct-device"),
		Out:    &printed,
		Wait:   func(time.Duration) { waits++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	if account != "acct-device" {
		t.Errorf("account = %q", account)
	}
	if waits == 0 {
		t.Error("the poll never waited — an unapproved code was read as approved")
	}

	for _, want := range []string{"/codex/device", "WXYZ-1234"} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("the instructions do not carry %q:\n%s", want, printed.String())
		}
	}
	if strings.Contains(printed.String(), "access-1") ||
		strings.Contains(printed.String(), "refresh-1") {
		t.Errorf("a token was printed:\n%s", printed.String())
	}

	secret, found, err := db.ProviderKeySecret(model.ProviderCodexOAuth)
	if err != nil || !found {
		t.Fatalf("the credential was not stored: %v %v", found, err)
	}
	creds, err := model.ParseCodexCredentials(secret)
	if err != nil {
		t.Fatal(err)
	}
	if creds.AccessToken != "access-1" || creds.RefreshToken != "refresh-1" ||
		creds.AccountID != "acct-device" {
		t.Errorf("stored credential = %+v", creds)
	}
	registry = model.NewRegistry(vaultOver(db))
	if !registry.SignedIn() || registry.Selected() != model.ProviderCodexOAuth {
		t.Errorf("signedIn = %v, provider = %q after a login",
			registry.SignedIn(), registry.Selected())
	}

	credentials, err := db.ListProviderKeys()
	if err != nil || len(credentials) != 1 {
		t.Fatalf("credentials = %v, %v", credentials, err)
	}
	if credentials[0].Provider != model.ProviderCodexOAuth {
		t.Errorf("credential = %+v", credentials[0])
	}

	removed, err := RunLogout(db)
	if err != nil || removed != 1 {
		t.Fatalf("logout removed %d: %v", removed, err)
	}
	if _, found, _ := db.ProviderKeySecret(model.ProviderCodexOAuth); found {
		t.Error("the sign-in survived the logout")
	}
	registry = model.NewRegistry(vaultOver(db))
	if registry.SignedIn() || registry.Selected() != model.ProviderMock {
		t.Errorf("signedIn = %v, provider = %q after a logout",
			registry.SignedIn(), registry.Selected())
	}

	if removed, err := RunLogout(db); err != nil || removed != 0 {
		t.Errorf("a second logout removed %d: %v", removed, err)
	}
}

func vaultOver(db *store.Store) vault { return vault{db} }
