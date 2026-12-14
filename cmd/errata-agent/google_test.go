package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/google"
	"errata-agent/internal/store"
)

const testClientJSON = `{"web":{` +
	`"client_id":"test-client.apps.googleusercontent.com",` +
	`"project_id":"errata-test",` +
	`"auth_uri":"https://accounts.google.com/o/oauth2/auth",` +
	`"token_uri":"https://oauth2.googleapis.com/token",` +
	`"client_secret":"test-secret",` +
	`"redirect_uris":["https://agent.example/google/callback"]}}`

func googleStore(t *testing.T, client string) *store.Store {
	t.Helper()
	dir := t.TempDir()
	if client != "" {
		if err := os.WriteFile(filepath.Join(dir, google.DefaultClientFile),
			[]byte(client), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestGoogleLoginPrintsALinkThatComesBackToTheServersCallback(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	db := googleStore(t, testClientJSON)
	out := &bytes.Buffer{}
	consent, err := RunGoogleLogin(db, GoogleLoginOptions{
		Identity: google.Owner, Scopes: "calendar", Out: out, Base: "https://agent.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(consent.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got := link.Query().Get("redirect_uri"); got != "https://agent.example/google/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	if !strings.Contains(out.String(), consent.URL) {
		t.Errorf("the link was not printed:\n%s", out)
	}
	saved, pending := google.PendingConsent(db, google.Owner)
	if !pending || saved.State != consent.State || saved.TaskID != "" {
		t.Errorf("pending = %+v, %v", saved, pending)
	}
	if _, pending := google.PendingConsent(db, google.Agent); pending {
		t.Error("the owner's sign-in left one waiting for the agent")
	}
}

func TestGoogleLoginRefusesWithoutAWebClient(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	_, err := RunGoogleLogin(googleStore(t, ""), GoogleLoginOptions{Base: "https://agent.example"})
	if err == nil || !strings.Contains(err.Error(), google.ClientFileEnv) {
		t.Errorf("with no file, err = %v", err)
	}
	desktop := strings.Replace(testClientJSON, `{"web":`, `{"installed":`, 1)
	_, err = RunGoogleLogin(googleStore(t, desktop), GoogleLoginOptions{Base: "https://agent.example"})
	if err == nil || !strings.Contains(err.Error(), "`web`") {
		t.Errorf("with a desktop client, err = %v", err)
	}
}

func TestGoogleLoginRefusesAScopeSetOrAnIdentityItDoesNotKnow(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	db := googleStore(t, testClientJSON)
	_, err := RunGoogleLogin(db, GoogleLoginOptions{Scopes: "everything",
		Base: "https://agent.example"})
	if err == nil || !strings.Contains(err.Error(), "scope set") {
		t.Errorf("err = %v", err)
	}
	_, err = RunGoogleLogin(db, GoogleLoginOptions{Identity: "alex",
		Base: "https://agent.example"})
	if err == nil || !strings.Contains(err.Error(), "agent and owner") {
		t.Errorf("err = %v", err)
	}
}
