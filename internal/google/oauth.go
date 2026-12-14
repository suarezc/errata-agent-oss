package google

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

const Integration = store.IntegrationGoogle

const OwnerIntegration = store.IntegrationGoogleOwner

type Identity string

const (
	Agent Identity = "agent"

	Owner Identity = "owner"
)

var Identities = []Identity{Agent, Owner}

func ParseIdentity(name string) (Identity, error) {
	switch Identity(strings.ToLower(strings.TrimSpace(name))) {
	case "", Agent:
		return Agent, nil
	case Owner:
		return Owner, nil
	}
	return "", fmt.Errorf("there is no identity called %q — there is agent and owner", name)
}

func IntegrationFor(identity Identity) string {
	if identity == Owner {
		return OwnerIntegration
	}
	return Integration
}

const ClientFileEnv = "GMAIL_OAUTH_CLIENT_FILE"

const DefaultClientFile = "gmail-oauth-client.json"

const (
	DefaultTokenURL = "https://oauth2.googleapis.com/token"
	DefaultAPIBase  = "https://www.googleapis.com"
	DefaultAuthURL  = "https://accounts.google.com/o/oauth2/auth"
)

const (
	ScopeCalendarReadonly = "https://www.googleapis.com/auth/calendar.readonly"
	ScopeGmailReadonly    = "https://www.googleapis.com/auth/gmail.readonly"

	ScopeCalendarEvents = "https://www.googleapis.com/auth/calendar.events"
	ScopeGmailSend      = "https://www.googleapis.com/auth/gmail.send"
	ScopeGmailCompose   = "https://www.googleapis.com/auth/gmail.compose"

	ScopeOpenID = "openid"
	ScopeEmail  = "email"
)

var ScopeSets = map[string][]string{
	"calendar": {ScopeCalendarReadonly, ScopeCalendarEvents},
	"gmail":    {ScopeGmailReadonly, ScopeGmailSend, ScopeGmailCompose},
}

const DefaultScopeSets = "calendar,gmail"

func ScopesFor(names string) ([]string, error) {
	out := []string{ScopeOpenID, ScopeEmail}
	seen := map[string]bool{ScopeOpenID: true, ScopeEmail: true}
	fields := strings.FieldsFunc(names, func(r rune) bool { return r == ',' || r == ' ' })
	if len(fields) == 0 {
		fields = strings.Split(DefaultScopeSets, ",")
	}
	for _, name := range fields {
		set, found := ScopeSets[strings.ToLower(strings.TrimSpace(name))]
		if !found {
			known := make([]string, 0, len(ScopeSets))
			for key := range ScopeSets {
				known = append(known, key)
			}
			return nil, fmt.Errorf("there is no scope set called %q — there is %s",
				name, strings.Join(sorted(known), " and "))
		}
		for _, scope := range set {
			if !seen[scope] {
				seen[scope] = true
				out = append(out, scope)
			}
		}
	}
	return out, nil
}

type OAuthClient struct {
	ID     string
	Secret string

	AuthURL  string
	TokenURL string
}

type clientFile struct {
	Web *struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		AuthURI      string `json:"auth_uri"`
		TokenURI     string `json:"token_uri"`
	} `json:"web"`
}

func ClientFilePath(dataDir string) string {
	if named := strings.TrimSpace(os.Getenv(ClientFileEnv)); named != "" {
		return named
	}
	return filepath.Join(dataDir, DefaultClientFile)
}

func ReadOAuthClient(path string) (OAuthClient, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return OAuthClient{}, false, nil
	}
	if err != nil {
		return OAuthClient{}, false, err
	}
	var file clientFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return OAuthClient{}, false, fmt.Errorf("%s is not a JSON OAuth client file", path)
	}
	if file.Web == nil || strings.TrimSpace(file.Web.ClientID) == "" {
		return OAuthClient{}, false, fmt.Errorf(
			"%s carries no `web` client — download the Web application client, whose "+
				"redirect URI is this server's %s, from the Google Cloud console and put "+
				"it there", path, CallbackPath)
	}
	return OAuthClient{
		ID:       strings.TrimSpace(file.Web.ClientID),
		Secret:   strings.TrimSpace(file.Web.ClientSecret),
		AuthURL:  strings.TrimSpace(file.Web.AuthURI),
		TokenURL: strings.TrimSpace(file.Web.TokenURI),
	}, true, nil
}

func (c OAuthClient) authURL() string {
	if c.AuthURL != "" {
		return c.AuthURL
	}
	return DefaultAuthURL
}

func (c OAuthClient) tokenURL() string {
	if c.TokenURL != "" {
		return c.TokenURL
	}
	return DefaultTokenURL
}

type Credential struct {
	RefreshToken string   `json:"refresh_token"`
	Scopes       []string `json:"scopes,omitempty"`
	Account      string   `json:"account,omitempty"`
}

func (c Credential) Has(scope string) bool {
	for _, granted := range c.Scopes {
		if granted == scope {
			return true
		}
	}
	return false
}

func (c Credential) JSON() string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(raw)
}

type Vault interface {
	NamedLogin(name string) (store.Login, bool, error)
}

func Stored(vault Vault, identity Identity) (Credential, bool) {
	if vault == nil {
		return Credential{}, false
	}
	login, found, err := vault.NamedLogin(IntegrationFor(identity))
	if err != nil || !found {
		return Credential{}, false
	}
	var credential Credential
	if json.Unmarshal([]byte(login.Password), &credential) != nil {
		return Credential{}, false
	}
	if strings.TrimSpace(credential.RefreshToken) == "" {
		return Credential{}, false
	}
	if credential.Account == "" {
		credential.Account = login.Username
	}
	return credential, true
}

func Save(db *store.Store, identity Identity, credential Credential) (store.Account, error) {
	if strings.TrimSpace(credential.RefreshToken) == "" {
		return store.Account{}, errors.New("a Google credential needs a refresh token")
	}
	account, err := db.SetNamedAccount(IntegrationFor(identity), IntegrationFor(identity),
		credential.Account, credential.JSON())
	if err != nil {
		return account, err
	}
	_ = ClearExpired(db, identity)
	return account, nil
}

func Forget(db *store.Store, identity Identity) (int, error) {
	removed := 0
	for {
		login, found, err := db.NamedLogin(IntegrationFor(identity))
		if err != nil {
			return removed, err
		}
		if !found {
			break
		}
		if _, err := db.DeleteAccount(login.ID); err != nil {
			return removed, err
		}
		removed++
	}
	if removed > 0 {
		_ = ClearExpired(db, identity)
	}
	return removed, nil
}

var ErrExpired = errors.New("the Google sign-in has expired")

var ErrNotFound = errors.New("Google has nothing at that address")

func SettingExpired(identity Identity) string {
	return "google.expired." + string(identity)
}

func ExpiredMessage(identity Identity) string {
	return fmt.Sprintf("Google sign-in for %s has expired", identity)
}

type expired struct {
	identity Identity
	reason   error
}

func (e expired) Error() string { return ExpiredMessage(e.identity) }
func (e expired) Unwrap() error { return e.reason }

type Expiry interface {
	SetSetting(key, value string) error
}

func MarkExpired(db Expiry, identity Identity) error {
	if db == nil {
		return nil
	}
	return db.SetSetting(SettingExpired(identity), time.Now().UTC().Format(time.RFC3339))
}

func ClearExpired(db Expiry, identity Identity) error {
	if db == nil {
		return nil
	}
	return db.SetSetting(SettingExpired(identity), "")
}

func ExpiredAt(db *store.Store, identity Identity) string {
	if db == nil {
		return ""
	}
	value, found, err := db.Setting(SettingExpired(identity))
	if err != nil || !found {
		return ""
	}
	return strings.TrimSpace(value)
}

type Client struct {
	Identity   Identity
	Credential Credential
	OAuth      OAuthClient

	TokenURL string
	APIBase  string
	HTTP     *http.Client

	Now func() time.Time

	Expiry Expiry

	mu      sync.Mutex
	access  string
	expires time.Time
}

func Open(db *store.Store, identity Identity) (*Client, bool) {
	if db == nil {
		return nil, false
	}
	credential, found := Stored(db, identity)
	if !found {
		return nil, false
	}
	oauth, found, err := ReadOAuthClient(ClientFilePath(db.DataDir()))
	if err != nil || !found {
		return nil, false
	}
	return &Client{Identity: identity, Credential: credential, OAuth: oauth, Expiry: db}, true
}

func (c *Client) identityOr() Identity {
	if c.Identity == "" {
		return Agent
	}
	return c.Identity
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) tokenURL() string {
	if strings.TrimSpace(c.TokenURL) != "" {
		return strings.TrimSpace(c.TokenURL)
	}
	return c.OAuth.tokenURL()
}

func (c *Client) apiBase() string {
	if strings.TrimSpace(c.APIBase) != "" {
		return strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	}
	return DefaultAPIBase
}

const tokenLead = 60 * time.Second

func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.access != "" && c.now().Add(tokenLead).Before(c.expires) {
		return c.access, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.Credential.RefreshToken},
		"client_id":     {c.OAuth.ID},
	}
	if c.OAuth.Secret != "" {
		form.Set("client_secret", c.OAuth.Secret)
	}
	token, err := c.postToken(ctx, form)
	if err != nil {

		if errors.Is(err, ErrExpired) {
			_ = MarkExpired(c.Expiry, c.identityOr())
			return "", expired{identity: c.identityOr(), reason: err}
		}
		return "", err
	}
	if token.AccessToken == "" {
		return "", errors.New("Google's token endpoint returned no access token")
	}

	_ = ClearExpired(c.Expiry, c.identityOr())
	c.access = token.AccessToken
	c.expires = c.now().Add(time.Duration(max64(token.ExpiresIn, 60)) * time.Second)
	return c.access, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (c *Client) postToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	return postToken(ctx, c.httpClient(), c.tokenURL(), form)
}

func postToken(ctx context.Context, client *http.Client, endpoint string,
	form url.Values) (tokenResponse, error) {

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Header.Set("accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		refusal := fmt.Errorf("Google's token endpoint answered %d: %s",
			res.StatusCode, errorFieldOf(body))

		if codeOf(body) == "invalid_grant" {
			return tokenResponse{}, fmt.Errorf("%w: %w", ErrExpired, refusal)
		}
		return tokenResponse{}, refusal
	}
	var token tokenResponse
	if err := json.Unmarshal(body, &token); err != nil {
		return tokenResponse{}, fmt.Errorf("Google's token endpoint answered %d with "+
			"something that is not JSON", res.StatusCode)
	}
	return token, nil
}

func codeOf(body []byte) string {
	var out struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &out) != nil {
		return ""
	}
	return strings.TrimSpace(out.Error)
}

func errorFieldOf(body []byte) string {
	var out struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &out) != nil || out.Error == "" {
		return "the reason was not readable"
	}
	if out.Description != "" {
		return out.Error + " — " + out.Description
	}
	return out.Error
}

func (c *Client) gmailBase() string {
	if strings.TrimSpace(c.APIBase) != "" {
		return strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	}
	return DefaultGmailBase
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.getAt(ctx, c.apiBase(), path, query, out)
}

func (c *Client) getAt(ctx context.Context, base, path string, query url.Values,
	out any) error {

	access, err := c.token(ctx)
	if err != nil {
		return err
	}
	endpoint := base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+access)
	req.Header.Set("accept", "application/json")
	res, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		err := fmt.Errorf("Google answered %d for %s: %s",
			res.StatusCode, path, apiErrorOf(body))
		if res.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		return err
	}
	return json.Unmarshal(body, out)
}

func (c *Client) post(ctx context.Context, base, path string, query url.Values,
	body any, out any) error {

	access, err := c.token(ctx)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	endpoint := base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+access)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json")
	res, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("Google answered %d for %s: %s",
			res.StatusCode, path, apiErrorOf(answer))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer, out)
}

func apiErrorOf(body []byte) string {
	var out struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &out) != nil || out.Error.Message == "" {
		return "the reason was not readable"
	}
	return out.Error.Message
}

const SettingConsent = "google.consent"

func SettingConsentFor(identity Identity) string {
	if identity == Owner {
		return SettingConsent + "." + string(Owner)
	}
	return SettingConsent
}

type SavedConsent struct {
	State       string   `json:"state"`
	Verifier    string   `json:"verifier"`
	RedirectURI string   `json:"redirect_uri"`
	Scopes      []string `json:"scopes"`
	Started     string   `json:"started"`

	Identity Identity `json:"identity,omitempty"`
	// TaskID and StepID are the work that asked; the callback resumes it.
	TaskID string `json:"task_id,omitempty"`
	StepID string `json:"step_id,omitempty"`
}

type Consent struct {
	URL          string
	State        string
	Verifier     string
	RedirectURI  string
	Scopes       []string
	Identity     Identity
	TaskID       string
	StepID       string
	clientID     string
	clientSecret string
	tokenURL     string
}

func StartConsent(oauth OAuthClient, identity Identity, redirectURI string,
	scopes []string) (Consent, error) {

	if strings.TrimSpace(oauth.ID) == "" {
		return Consent{}, errors.New("the OAuth client has no client id")
	}
	verifier, err := randomToken(64)
	if err != nil {
		return Consent{}, err
	}
	state, err := randomToken(16)
	if err != nil {
		return Consent{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id":             {oauth.ID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"scope":                 {strings.Join(scopes, " ")},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
		// The new grant replaces the stored one, so it keeps what was granted before.
		"include_granted_scopes": {"true"},
		"state":                  {state},
	}
	return Consent{
		URL:          oauth.authURL() + "?" + query.Encode(),
		State:        state,
		Verifier:     verifier,
		RedirectURI:  redirectURI,
		Scopes:       scopes,
		Identity:     identity,
		clientID:     oauth.ID,
		clientSecret: oauth.Secret,
		tokenURL:     oauth.tokenURL(),
	}, nil
}

func (c Consent) Saved() SavedConsent {
	return SavedConsent{
		State: c.State, Verifier: c.Verifier, RedirectURI: c.RedirectURI,
		Scopes: c.Scopes, Started: time.Now().UTC().Format(time.RFC3339),
		Identity: c.Identity, TaskID: c.TaskID, StepID: c.StepID,
	}
}

func ResumeConsent(oauth OAuthClient, saved SavedConsent) Consent {
	return Consent{
		State: saved.State, Verifier: saved.Verifier, RedirectURI: saved.RedirectURI,
		Scopes: saved.Scopes, Identity: saved.Identity, TaskID: saved.TaskID,
		StepID: saved.StepID, clientID: oauth.ID, clientSecret: oauth.Secret, tokenURL: oauth.tokenURL(),
	}
}

func SaveConsent(db *store.Store, consent Consent) error {
	raw, err := json.Marshal(consent.Saved())
	if err != nil {
		return err
	}
	return db.SetSetting(SettingConsentFor(consent.Identity), string(raw))
}

func PendingConsent(db *store.Store, identity Identity) (SavedConsent, bool) {
	if db == nil {
		return SavedConsent{}, false
	}
	raw, found, err := db.Setting(SettingConsentFor(identity))
	if err != nil || !found || strings.TrimSpace(raw) == "" {
		return SavedConsent{}, false
	}
	var saved SavedConsent
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Verifier == "" {
		return SavedConsent{}, false
	}
	if saved.Identity == "" {
		saved.Identity = identity
	}
	return saved, true
}

func ClearConsent(db *store.Store, identity Identity) error {
	return db.SetSetting(SettingConsentFor(identity), "")
}

func Exchange(ctx context.Context, client *http.Client, consent Consent,
	code, tokenURL string) (Credential, string, error) {

	if strings.TrimSpace(code) == "" {
		return Credential{}, "", errors.New("there is no code to exchange")
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	endpoint := strings.TrimSpace(tokenURL)
	if endpoint == "" {
		endpoint = consent.tokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {strings.TrimSpace(code)},
		"client_id":     {consent.clientID},
		"code_verifier": {consent.Verifier},
		"redirect_uri":  {consent.RedirectURI},
	}
	if consent.clientSecret != "" {
		form.Set("client_secret", consent.clientSecret)
	}
	token, err := postToken(ctx, client, endpoint, form)
	if err != nil {
		return Credential{}, "", err
	}
	if strings.TrimSpace(token.RefreshToken) == "" {
		return Credential{}, "", errors.New(
			"Google returned no refresh token — the account has consented before, so the " +
				"grant has to be removed at myaccount.google.com/permissions and the " +
				"sign-in run again")
	}
	credential := Credential{
		RefreshToken: token.RefreshToken,
		Scopes:       strings.Fields(token.Scope),
	}
	if len(credential.Scopes) == 0 {
		credential.Scopes = consent.Scopes
	}
	credential.Account = EmailFromIDToken(token.IDToken)
	return credential, token.AccessToken, nil
}

func EmailFromIDToken(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	return strings.TrimSpace(claims.Email)
}

func UserInfoEmail(ctx context.Context, client *http.Client, apiBase, accessToken string) string {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = DefaultAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/oauth2/v3/userinfo", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("authorization", "Bearer "+accessToken)
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var out struct {
		Email string `json:"email"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out) != nil {
		return ""
	}
	return strings.TrimSpace(out.Email)
}

func randomToken(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func sorted(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}
