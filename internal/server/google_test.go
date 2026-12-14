package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const googleClientJSON = `{"web":{` +
	`"client_id":"test-client.apps.googleusercontent.com",` +
	`"auth_uri":"https://accounts.google.com/o/oauth2/auth",` +
	`"token_uri":"https://oauth2.googleapis.com/token",` +
	`"client_secret":"test-secret","redirect_uris":["https://agent.example/google/callback"]}}`

const googleRefresh = "refresh-value-that-must-not-leak"

func signInToGoogle(t *testing.T, c *client) {
	t.Helper()
	signInToGoogleAs(t, c, google.Agent, "agent@errata.example",
		google.ScopeOpenID, google.ScopeEmail, google.ScopeCalendarReadonly)
}

func signInToGoogleAs(t *testing.T, c *client, identity google.Identity,
	account string, scopes ...string) {

	t.Helper()
	if err := os.WriteFile(filepath.Join(c.dir, google.DefaultClientFile),
		[]byte(googleClientJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	credential := google.Credential{
		RefreshToken: googleRefresh, Account: account, Scopes: scopes,
	}
	c.do(http.MethodPost, "/credentials", map[string]any{
		"name": google.IntegrationFor(identity), "host": google.IntegrationFor(identity),
		"username": credential.Account,
		"secret":   credential.JSON(),
	}, http.StatusOK, nil)
}

func googleStatusOf(t *testing.T, c *client, identity google.Identity) map[string]any {
	t.Helper()
	var status map[string]any
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	raw := asJSON(t, status)
	if strings.Contains(raw, googleRefresh) {
		t.Fatalf("/status carries the refresh token: %s", raw)
	}
	all, ok := status["google"].(map[string]any)
	if !ok {
		t.Fatalf("/status has no google block: %s", raw)
	}
	block, ok := all[string(identity)].(map[string]any)
	if !ok {
		t.Fatalf("/status.google has no %s block: %s", identity, raw)
	}
	return block
}

func toolNames(t *testing.T, c *client, stepID string) []string {
	t.Helper()
	var served struct {
		Tools []model.ToolDef `json:"tools"`
	}
	c.do(http.MethodGet, "/steps/"+stepID+"/tools", nil, http.StatusOK, &served)
	names := make([]string, 0, len(served.Tools))
	for _, def := range served.Tools {
		names = append(names, def.Name)
	}
	return names
}

func hasName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func TestWithoutAGoogleSignInNoGoogleToolIsOffered(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t, spendScript()...)

	off := googleStatusOf(t, c, google.Agent)
	if off["on"] != false || off["account"] != "" {
		t.Errorf("status.google = %+v", off)
	}
	if scopes, ok := off["scopes"].([]any); !ok || len(scopes) != 0 {
		t.Errorf("status.google.scopes = %#v", off["scopes"])
	}

	task := c.ingest(spendBrief)
	c.core.Wait()
	thread := c.thread(task.ID)
	checked := 0
	for _, step := range thread.Steps {
		names := toolNames(t, c, step.ID)
		for _, tool := range []string{"calendar_events", "mail_search", "mail_read"} {
			if hasName(names, tool) {
				t.Errorf("step %s (%s) was offered %s with no sign-in: %v",
					step.ID, step.Kind, tool, names)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no step's tools to read")
	}
}

func TestWithACredentialTheCalendarIsOfferedAndStatusSaysWhoseItIs(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t, spendScript()...)
	signInToGoogle(t, c)

	on := googleStatusOf(t, c, google.Agent)
	if on["on"] != true || on["account"] != "agent@errata.example" || on["expired"] != false {
		t.Errorf("status.google.agent = %+v", on)
	}

	owner := googleStatusOf(t, c, google.Owner)
	if owner["on"] != false || owner["account"] != "" {
		t.Errorf("status.google.owner = %+v", owner)
	}
	scopes, ok := on["scopes"].([]any)
	if !ok || len(scopes) != 3 || scopes[2] != google.ScopeCalendarReadonly {
		t.Errorf("status.google.scopes = %#v", on["scopes"])
	}

	task := c.ingest(spendBrief)
	c.core.Wait()
	thread := c.thread(task.ID)
	offered := 0
	for _, step := range thread.Steps {
		if hasName(toolNames(t, c, step.ID), "calendar_events") {
			offered++
		}
	}
	if offered == 0 {
		t.Fatalf("no worker was offered the calendar; steps: %s", stepKinds(thread))
	}

	var accounts []store.Account
	c.do(http.MethodGet, "/credentials", nil, http.StatusOK, &accounts)
	found := false
	for _, account := range accounts {
		if account.Name == google.Integration && account.Username == "agent@errata.example" {
			found = true
		}
	}
	if !found {
		t.Errorf("the Google account is not on the credentials list: %+v", accounts)
	}
	raw, err := json.Marshal(accounts)
	if err != nil || strings.Contains(string(raw), googleRefresh) {
		t.Errorf("the accounts list carries the refresh token: %s", raw)
	}
}

func stepKinds(thread core.Thread) string {
	kinds := make([]string, 0, len(thread.Steps))
	for _, step := range thread.Steps {
		kinds = append(kinds, string(step.Kind))
	}
	return strings.Join(kinds, ", ")
}

func TestTheMailToolsAreOfferedOnlyWhereAMailboxWasActuallyGranted(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	c := newClient(t, spendScript()...)
	signInToGoogleAs(t, c, google.Owner, "alex.rivera@example.com",
		google.ScopeOpenID, google.ScopeEmail, google.ScopeGmailReadonly)

	owner := googleStatusOf(t, c, google.Owner)
	if owner["on"] != true || owner["account"] != "alex.rivera@example.com" {
		t.Errorf("status.google.owner = %+v", owner)
	}
	scopes, ok := owner["scopes"].([]any)
	if !ok || len(scopes) != 3 || scopes[2] != google.ScopeGmailReadonly {
		t.Errorf("status.google.owner.scopes = %#v", owner["scopes"])
	}

	if agent := googleStatusOf(t, c, google.Agent); agent["on"] != false {
		t.Errorf("status.google.agent = %+v", agent)
	}

	task := c.ingest(spendBrief)
	c.core.Wait()
	thread := c.thread(task.ID)
	mail, calendar := 0, 0
	for _, step := range thread.Steps {
		names := toolNames(t, c, step.ID)
		if hasName(names, "mail_search") && hasName(names, "mail_read") {
			mail++
		}
		if hasName(names, "calendar_events") {
			calendar++
		}
	}
	if mail == 0 {
		t.Fatalf("no worker was offered the mail; steps: %s", stepKinds(thread))
	}

	if calendar != 0 {
		t.Errorf("the calendar is on %d steps with only a mail grant", calendar)
	}
}
