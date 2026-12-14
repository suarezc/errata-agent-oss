package google

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

const clientJSON = `{"web":{` +
	`"client_id":"test-client.apps.googleusercontent.com",` +
	`"project_id":"errata-test",` +
	`"auth_uri":"https://accounts.google.com/o/oauth2/auth",` +
	`"token_uri":"https://oauth2.googleapis.com/token",` +
	`"auth_provider_x509_cert_url":"https://www.googleapis.com/oauth2/v1/certs",` +
	`"client_secret":"test-secret",` +
	`"redirect_uris":["https://agent.example/google/callback"]}}`

func writeClient(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), DefaultClientFile)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func idToken(email string) string {
	payload, _ := json.Marshal(map[string]string{"email": email})
	return "x." + base64.RawURLEncoding.EncodeToString(payload) + ".y"
}

func TestTheWebClientIsReadByShape(t *testing.T) {
	oauth, found, err := ReadOAuthClient(writeClient(t, clientJSON))
	if err != nil || !found {
		t.Fatalf("ReadOAuthClient = %v, %v", found, err)
	}
	if oauth.ID != "test-client.apps.googleusercontent.com" || oauth.Secret != "test-secret" {
		t.Errorf("client = %+v", oauth)
	}
	if oauth.tokenURL() != DefaultTokenURL || oauth.authURL() != DefaultAuthURL {
		t.Errorf("endpoints = %s, %s", oauth.authURL(), oauth.tokenURL())
	}

	if _, found, err := ReadOAuthClient(filepath.Join(t.TempDir(), "nothing.json")); found || err != nil {
		t.Errorf("a missing file = %v, %v", found, err)
	}

	_, _, err = ReadOAuthClient(writeClient(t, `{"installed":{"client_id":"x"}}`))
	if err == nil || !strings.Contains(err.Error(), "`web`") {
		t.Errorf("a desktop client = %v", err)
	}
}

func TestTheClientFilePathIsTheEnvironmentThenTheDataDirectory(t *testing.T) {

	dataDir := t.TempDir()
	t.Setenv(ClientFileEnv, "")
	want := filepath.Join(dataDir, DefaultClientFile)
	if got := ClientFilePath(dataDir); got != want {
		t.Errorf("unset = %s, want %s", got, want)
	}
	named := filepath.Join(t.TempDir(), "named-client.json")
	t.Setenv(ClientFileEnv, named)
	if got := ClientFilePath(dataDir); got != named {
		t.Errorf("set = %s, want %s", got, named)
	}
}

func TestTheGrantIsBothMailAndCalendarBothWays(t *testing.T) {
	scopes, err := ScopesFor("")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ScopeOpenID, ScopeEmail, ScopeCalendarReadonly, ScopeCalendarEvents,
		ScopeGmailReadonly, ScopeGmailSend, ScopeGmailCompose}
	if strings.Join(scopes, " ") != strings.Join(want, " ") {
		t.Errorf("default scopes = %v, want %v", scopes, want)
	}

	known := map[string]bool{ScopeCalendarReadonly: true, ScopeCalendarEvents: true,
		ScopeGmailReadonly: true, ScopeGmailSend: true, ScopeGmailCompose: true}
	for _, scope := range scopes {
		if strings.Contains(scope, "auth/") && !known[scope] {
			t.Errorf("%s is asked for and is not one of the five", scope)
		}
	}

	one, err := ScopesFor("calendar")
	if err != nil || len(one) != 4 || one[2] != ScopeCalendarReadonly ||
		one[3] != ScopeCalendarEvents {
		t.Fatalf("calendar = %v, %v", one, err)
	}
	if _, err := ScopesFor("everything"); err == nil {
		t.Error("an unknown scope set was accepted")
	}
}

func TestAnIdentityIsAgentOrOwnerAndEmptyIsTheAgent(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Identity
	}{{"", Agent}, {"agent", Agent}, {"owner", Owner}, {" OWNER ", Owner}} {
		got, err := ParseIdentity(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseIdentity(%q) = %q, %v", c.in, got, err)
		}
	}
	if _, err := ParseIdentity("alex"); err == nil {
		t.Error("a third identity was accepted")
	}

	if IntegrationFor(Agent) != Integration || IntegrationFor("") != Integration {
		t.Errorf("the agent's row moved: %q", IntegrationFor(Agent))
	}
	if IntegrationFor(Owner) == Integration {
		t.Error("both identities are on one row, so a read of one is a coin toss")
	}
}

func TestTheConsentURLCarriesPKCEAndAsksForARefreshToken(t *testing.T) {
	oauth, _, err := ReadOAuthClient(writeClient(t, clientJSON))
	if err != nil {
		t.Fatal(err)
	}
	scopes, _ := ScopesFor("calendar")
	consent, err := StartConsent(oauth, Agent, "http://127.0.0.1:41234", scopes)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(consent.URL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	sum := sha256.Sum256([]byte(consent.Verifier))
	for name, want := range map[string]string{
		"client_id":              oauth.ID,
		"redirect_uri":           "http://127.0.0.1:41234",
		"response_type":          "code",
		"code_challenge_method":  "S256",
		"code_challenge":         base64.RawURLEncoding.EncodeToString(sum[:]),
		"access_type":            "offline",
		"prompt":                 "consent",
		"include_granted_scopes": "true",
		"state":                  consent.State,
		"scope":                  strings.Join(scopes, " "),
	} {
		if got := query.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	if strings.Contains(consent.URL, "test-secret") {
		t.Error("the client secret is in the consent URL")
	}
}

func TestARefreshTokenAndTheScopesGrantedGoOnFileUnderTheAPIsOwnHost(t *testing.T) {
	db := testStore(t)
	if _, found := Stored(db, Agent); found {
		t.Fatal("a fresh store had a Google credential")
	}
	credential := Credential{
		RefreshToken: "refresh-value", Account: "agent@errata.example",
		Scopes: []string{ScopeCalendarReadonly},
	}
	if _, err := Save(db, Agent, credential); err != nil {
		t.Fatal(err)
	}
	back, found := Stored(db, Agent)
	if !found || back.RefreshToken != "refresh-value" || back.Account != "agent@errata.example" {
		t.Fatalf("Stored = %+v, %v", back, found)
	}

	if !back.Has(ScopeCalendarReadonly) || back.Has(ScopeGmailReadonly) {
		t.Errorf("scopes = %v", back.Scopes)
	}

	accounts, err := db.ListAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts = %+v, %v", accounts, err)
	}
	if accounts[0].Name != Integration || accounts[0].Username != "agent@errata.example" {
		t.Errorf("account = %+v", accounts[0])
	}
	encoded, err := json.Marshal(accounts[0])
	if err != nil || strings.Contains(string(encoded), "refresh-value") {
		t.Errorf("the account serialised with the token in it: %s", encoded)
	}

	if _, err := Save(db, Agent,
		Credential{RefreshToken: "second", Account: "agent@errata.example"}); err != nil {
		t.Fatal(err)
	}
	if accounts, _ := db.ListAccounts(); len(accounts) != 1 {
		t.Errorf("a second login left %d rows", len(accounts))
	}

	removed, err := Forget(db, Agent)
	if err != nil || removed != 1 {
		t.Fatalf("Forget = %d, %v", removed, err)
	}
	if _, found := Stored(db, Agent); found {
		t.Error("the credential survived google-logout")
	}
}

func TestEachIdentityIsItsOwnRowAndForgettingOneLeavesTheOther(t *testing.T) {
	db := testStore(t)

	for _, identity := range Identities {
		if _, found := Stored(db, identity); found {
			t.Errorf("a fresh store had a credential for the %s", identity)
		}
	}

	if _, err := Save(db, Agent, Credential{RefreshToken: "agent-refresh",
		Account: "agent@errata.example", Scopes: []string{ScopeCalendarReadonly}}); err != nil {
		t.Fatal(err)
	}
	if _, found := Stored(db, Owner); found {
		t.Fatal("the agent's credential answered a read of the owner's")
	}

	if _, err := Save(db, Owner, Credential{RefreshToken: "owner-refresh",
		Account: "alex.rivera@example.com",
		Scopes:  []string{ScopeGmailReadonly, ScopeCalendarReadonly}}); err != nil {
		t.Fatal(err)
	}
	agent, found := Stored(db, Agent)
	if !found || agent.RefreshToken != "agent-refresh" {
		t.Errorf("the agent = %+v", agent)
	}
	owner, found := Stored(db, Owner)
	if !found || owner.RefreshToken != "owner-refresh" ||
		owner.Account != "alex.rivera@example.com" {
		t.Errorf("the owner = %+v", owner)
	}
	if !owner.Has(ScopeGmailReadonly) || agent.Has(ScopeGmailReadonly) {
		t.Errorf("the mailbox grant landed on the wrong identity: %v / %v",
			agent.Scopes, owner.Scopes)
	}

	accounts, err := db.ListAccounts()
	if err != nil || len(accounts) != 2 {
		t.Fatalf("accounts = %+v, %v", accounts, err)
	}
	encoded, err := json.Marshal(accounts)
	if err != nil || strings.Contains(string(encoded), "refresh") {
		t.Errorf("the accounts list carries a token: %s", encoded)
	}

	removed, err := Forget(db, Owner)
	if err != nil || removed != 1 {
		t.Fatalf("Forget(owner) = %d, %v", removed, err)
	}
	if _, found := Stored(db, Owner); found {
		t.Error("the owner's credential survived its own logout")
	}
	if _, found := Stored(db, Agent); !found {
		t.Error("forgetting the owner took the agent's credential with it")
	}
}

func TestAConsentInProgressIsPerIdentity(t *testing.T) {
	db := testStore(t)
	oauth, _, err := ReadOAuthClient(writeClient(t, clientJSON))
	if err != nil {
		t.Fatal(err)
	}
	scopes, _ := ScopesFor("")
	for _, identity := range Identities {
		consent, err := StartConsent(oauth, identity, "http://127.0.0.1:41234", scopes)
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveConsent(db, consent); err != nil {
			t.Fatal(err)
		}
	}
	saved := map[Identity]SavedConsent{}
	for _, identity := range Identities {
		one, found := PendingConsent(db, identity)
		if !found || one.Identity != identity {
			t.Fatalf("%s: pending = %+v, %v", identity, one, found)
		}
		saved[identity] = one
	}
	if saved[Agent].Verifier == saved[Owner].Verifier {
		t.Error("the second sign-in overwrote the first one's verifier")
	}
	if err := ClearConsent(db, Owner); err != nil {
		t.Fatal(err)
	}
	if _, found := PendingConsent(db, Owner); found {
		t.Error("a cleared consent is still pending")
	}
	if _, found := PendingConsent(db, Agent); !found {
		t.Error("clearing the owner's consent took the agent's with it")
	}
}

func TestAnAccessTokenIsCachedUntilItIsAboutToExpire(t *testing.T) {
	refreshes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("grant_type") != "refresh_token" ||
			r.Form.Get("refresh_token") != "refresh-value" {
			t.Errorf("refresh form = %v", r.Form)
		}
		refreshes++
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
	}))
	defer server.Close()

	clock := time.Date(2026, 9, 4, 9, 0, 0, 0, time.UTC)
	client := &Client{
		Credential: Credential{RefreshToken: "refresh-value"},
		OAuth:      OAuthClient{ID: "test-client", Secret: "test-secret"},
		TokenURL:   server.URL,
		Now:        func() time.Time { return clock },
	}
	for i := 0; i < 3; i++ {
		if _, err := client.token(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if refreshes != 1 {
		t.Errorf("three calls refreshed %d times", refreshes)
	}

	clock = clock.Add(time.Hour)
	if _, err := client.token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if refreshes != 2 {
		t.Errorf("an expired token refreshed %d times", refreshes)
	}
}

func TestARefusedRefreshSaysWhyAndNeverEchoesTheToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
	}))
	defer server.Close()

	db := testStore(t)
	client := &Client{
		Identity:   Owner,
		Credential: Credential{RefreshToken: "revoked-value"},
		OAuth:      OAuthClient{ID: "test-client"},
		TokenURL:   server.URL,
		Expiry:     db,
	}
	_, err := client.token(context.Background())
	if err == nil {
		t.Fatal("a revoked token refreshed")
	}

	if err.Error() != "Google sign-in for owner has expired" {
		t.Errorf("the message a worker reads = %v", err)
	}
	if !errors.Is(err, ErrExpired) {
		t.Errorf("an expired sign-in is not told from a network failure: %v", err)
	}
	if reason := errors.Unwrap(err); reason == nil ||
		!strings.Contains(reason.Error(), "invalid_grant") {
		t.Errorf("Google's own reason is not under it: %v", errors.Unwrap(err))
	}
	if strings.Contains(err.Error(), "revoked-value") {
		t.Errorf("the refresh token is in the error: %v", err)
	}

	if ExpiredAt(db, Owner) == "" {
		t.Error("a refused refresh left nothing on the record")
	}
	if ExpiredAt(db, Agent) != "" {
		t.Error("the owner's expiry was written on the agent's slot")
	}

	if _, err := Save(db, Owner, Credential{RefreshToken: "new", Account: "x@y"}); err != nil {
		t.Fatal(err)
	}
	if ExpiredAt(db, Owner) != "" {
		t.Error("a fresh sign-in left the old expiry standing")
	}
}

func TestTheCodeIsExchangedWithTheVerifierAndTheAccountComesOffTheIDToken(t *testing.T) {
	var form url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		form = r.Form
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-1","refresh_token":"refresh-1",` +
			`"expires_in":3600,"scope":"openid email ` + ScopeCalendarReadonly + `",` +
			`"id_token":"` + idToken("agent@errata.example") + `"}`))
	}))
	defer server.Close()

	oauth, _, err := ReadOAuthClient(writeClient(t, clientJSON))
	if err != nil {
		t.Fatal(err)
	}
	scopes, _ := ScopesFor("calendar")
	consent, err := StartConsent(oauth, Agent, "http://127.0.0.1:41234", scopes)
	if err != nil {
		t.Fatal(err)
	}
	credential, access, err := Exchange(context.Background(), server.Client(),
		consent, "the-code", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "the-code" ||
		form.Get("code_verifier") != consent.Verifier ||
		form.Get("redirect_uri") != "http://127.0.0.1:41234" ||
		form.Get("client_id") != oauth.ID || form.Get("client_secret") != "test-secret" {
		t.Errorf("exchange form = %v", form)
	}
	if credential.RefreshToken != "refresh-1" || access != "access-1" {
		t.Errorf("credential = %+v, access %q", credential, access)
	}
	if credential.Account != "agent@errata.example" {
		t.Errorf("account = %q", credential.Account)
	}

	if strings.Join(credential.Scopes, " ") != "openid email "+ScopeCalendarReadonly {
		t.Errorf("scopes = %v", credential.Scopes)
	}
}

func TestAGrantWithNoRefreshTokenSaysHowToFixIt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
	}))
	defer server.Close()

	oauth, _, _ := ReadOAuthClient(writeClient(t, clientJSON))
	scopes, _ := ScopesFor("calendar")
	consent, _ := StartConsent(oauth, Agent, "http://127.0.0.1:41234", scopes)
	_, _, err := Exchange(context.Background(), server.Client(), consent, "the-code", server.URL)
	if err == nil || !strings.Contains(err.Error(), "permissions") {
		t.Errorf("err = %v", err)
	}
}

func TestTheAccountCanComeOffTheUserinfoEndpointInstead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/v3/userinfo" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("authorization") != "Bearer access-1" {
			t.Errorf("authorization = %q", r.Header.Get("authorization"))
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"email":"agent@errata.example"}`))
	}))
	defer server.Close()

	if got := UserInfoEmail(context.Background(), server.Client(), server.URL, "access-1"); got != "agent@errata.example" {
		t.Errorf("UserInfoEmail = %q", got)
	}
	if got := EmailFromIDToken("not-a-jwt"); got != "" {
		t.Errorf("a token that is not one = %q", got)
	}
}

func TestOpenIsOffWithoutBothHalves(t *testing.T) {
	db := testStore(t)

	t.Setenv(ClientFileEnv, "")

	if _, found := Open(db, Agent); found {
		t.Error("a bare server had a Google client")
	}
	if _, err := Save(db, Agent,
		Credential{RefreshToken: "r", Account: "agent@errata.example"}); err != nil {
		t.Fatal(err)
	}

	if _, found := Open(db, Agent); found {
		t.Error("a credential with no OAuth client was on")
	}
	t.Setenv(ClientFileEnv, writeClient(t, clientJSON))
	if _, found := Open(db, Agent); !found {
		t.Error("both halves present and still off")
	}

	if _, found := Open(db, Owner); found {
		t.Error("the agent's credential opened a client for the owner")
	}
}
