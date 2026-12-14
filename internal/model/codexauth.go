package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	CodexAuthIssuer = "https://auth.openai.com"

	CodexOAuthClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

	codexDeviceRedirectURI = CodexAuthIssuer + "/deviceauth/callback"

	codexAuthClaim = "https://api.openai.com/auth"
)

type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

type CodexCredentials struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`

	AccountID string `json:"account_id,omitempty"`
	IDToken   string `json:"id_token,omitempty"`

	ExpiresAt int64 `json:"expires_at,omitempty"`
}

func (c CodexCredentials) JSON() string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

func (c CodexCredentials) Complete() bool {
	return strings.TrimSpace(c.AccessToken) != "" && strings.TrimSpace(c.AccountID) != ""
}

type codexTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (t codexTokenResponse) credentials(previous CodexCredentials) CodexCredentials {
	next := CodexCredentials{
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		IDToken:      t.IDToken,
	}
	if next.RefreshToken == "" {
		next.RefreshToken = previous.RefreshToken
	}
	if next.IDToken == "" {
		next.IDToken = previous.IDToken
	}
	if t.ExpiresIn > 0 {
		next.ExpiresAt = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second).UnixMilli()
	}
	next.AccountID = next.accountID(previous.AccountID)
	return next
}

func (c CodexCredentials) accountID(fallback string) string {
	for _, token := range []string{c.IDToken, c.AccessToken} {
		if id := AccountIDFromJWT(token); id != "" {
			return id
		}
	}
	return fallback
}

func AccountIDFromJWT(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		AccountID string `json:"chatgpt_account_id"`
		Auth      *struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
		Organizations []struct {
			ID string `json:"id"`
		} `json:"organizations"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		return ""
	}
	if claims.AccountID != "" {
		return claims.AccountID
	}
	if claims.Auth != nil && claims.Auth.AccountID != "" {
		return claims.Auth.AccountID
	}
	if len(claims.Organizations) > 0 && claims.Organizations[0].ID != "" {
		return claims.Organizations[0].ID
	}
	return ""
}

func ParseCodexCredentials(blob string) (CodexCredentials, error) {
	text := strings.TrimSpace(blob)
	if text == "" {
		return CodexCredentials{}, errors.New("nothing pasted")
	}

	var creds CodexCredentials
	switch {
	case strings.HasPrefix(text, "{"):
		var envelope struct {
			CodexCredentials
			Tokens *CodexCredentials `json:"tokens"`
		}
		if err := json.Unmarshal([]byte(text), &envelope); err != nil {
			return CodexCredentials{}, fmt.Errorf("that is not valid JSON: %w", err)
		}
		creds = envelope.CodexCredentials
		if envelope.Tokens != nil && envelope.Tokens.AccessToken != "" {
			creds = *envelope.Tokens
		}
	case strings.ContainsAny(text, "=:\n"):
		creds = parseCodexFields(text)
	default:
		creds.AccessToken = text
	}

	creds.AccessToken = strings.TrimSpace(creds.AccessToken)
	creds.RefreshToken = strings.TrimSpace(creds.RefreshToken)
	creds.AccountID = strings.TrimSpace(creds.AccountID)
	if creds.AccessToken == "" {
		return CodexCredentials{}, errors.New("no access_token in what was pasted")
	}
	creds.AccountID = creds.accountID(creds.AccountID)
	if creds.AccountID == "" {
		return CodexCredentials{}, errors.New(
			"no account_id in what was pasted, and the token does not carry one — add account_id")
	}
	return creds, nil
}

func parseCodexFields(text string) CodexCredentials {
	var creds CodexCredentials
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), ","))
		cut := strings.IndexAny(line, "=:")
		if cut <= 0 {
			continue
		}
		name := strings.ToLower(strings.Trim(strings.TrimSpace(line[:cut]), `"`))
		value := strings.Trim(strings.TrimSpace(line[cut+1:]), `"`)
		switch strings.ReplaceAll(name, "-", "_") {
		case "access_token", "access", "accesstoken":
			creds.AccessToken = value
		case "refresh_token", "refresh", "refreshtoken":
			creds.RefreshToken = value
		case "account_id", "accountid", "chatgpt_account_id":
			creds.AccountID = value
		case "id_token", "idtoken":
			creds.IDToken = value
		}
	}
	return creds
}

func RefreshCodexCredentials(ctx context.Context, doer Doer, issuer string, current CodexCredentials) (CodexCredentials, error) {
	if strings.TrimSpace(current.RefreshToken) == "" {
		return CodexCredentials{}, errors.New("no refresh token stored")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {current.RefreshToken},
		"client_id":     {CodexOAuthClientID},
	}
	var token codexTokenResponse
	if err := postForm(ctx, doer, issuerOr(issuer)+"/oauth/token", form, &token); err != nil {
		return CodexCredentials{}, err
	}
	if token.AccessToken == "" {
		return CodexCredentials{}, errors.New("the token endpoint returned no access token")
	}
	return token.credentials(current), nil
}

type CodexDeviceLogin struct {
	DeviceAuthID string `json:"deviceAuthId"`
	UserCode     string `json:"userCode"`

	VerificationURL string `json:"verificationUrl"`

	IntervalSeconds int `json:"intervalSeconds"`

	ExpiresInSeconds int `json:"expiresInSeconds"`
}

type deviceAuthInit struct {
	DeviceAuthID string          `json:"device_auth_id"`
	UserCode     string          `json:"user_code"`
	Interval     json.RawMessage `json:"interval"`
	ExpiresIn    json.RawMessage `json:"expires_in"`
}

func StartCodexDeviceLogin(ctx context.Context, doer Doer, issuer string) (CodexDeviceLogin, error) {
	base := issuerOr(issuer)
	var init deviceAuthInit
	body, _ := json.Marshal(map[string]string{"client_id": CodexOAuthClientID})
	if err := postJSON(ctx, doer, base+"/api/accounts/deviceauth/usercode", body, &init, nil); err != nil {
		return CodexDeviceLogin{}, err
	}
	if init.DeviceAuthID == "" || init.UserCode == "" {
		return CodexDeviceLogin{}, errors.New("OpenAI did not return a device code")
	}
	interval := looseInt(init.Interval)
	if interval < 1 {
		interval = 5
	}
	expires := looseInt(init.ExpiresIn)
	if expires < 1 {
		expires = 15 * 60
	}
	return CodexDeviceLogin{
		DeviceAuthID:     init.DeviceAuthID,
		UserCode:         init.UserCode,
		VerificationURL:  base + "/codex/device",
		IntervalSeconds:  interval,
		ExpiresInSeconds: expires,
	}, nil
}

func PollCodexDeviceLogin(ctx context.Context, doer Doer, issuer string, login CodexDeviceLogin) (creds CodexCredentials, pending bool, err error) {
	base := issuerOr(issuer)
	body, _ := json.Marshal(map[string]string{
		"device_auth_id": login.DeviceAuthID,
		"user_code":      login.UserCode,
	})
	var granted struct {
		AuthorizationCode string `json:"authorization_code"`
		CodeVerifier      string `json:"code_verifier"`
	}
	notYet := func(status int) bool {
		return status == http.StatusForbidden || status == http.StatusNotFound
	}
	if err := postJSON(ctx, doer, base+"/api/accounts/deviceauth/token", body, &granted, notYet); err != nil {
		if errors.Is(err, errPendingApproval) {
			return CodexCredentials{}, true, nil
		}
		return CodexCredentials{}, false, err
	}
	if granted.AuthorizationCode == "" {
		return CodexCredentials{}, true, nil
	}

	var token codexTokenResponse
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {granted.AuthorizationCode},
		"redirect_uri":  {codexDeviceRedirectURI},
		"client_id":     {CodexOAuthClientID},
		"code_verifier": {granted.CodeVerifier},
	}
	if err := postForm(ctx, doer, base+"/oauth/token", form, &token); err != nil {
		return CodexCredentials{}, false, err
	}
	next := token.credentials(CodexCredentials{})
	if !next.Complete() {
		return CodexCredentials{}, false, errors.New(
			"signed in, but the tokens carry no ChatGPT account id")
	}
	return next, false, nil
}

var errPendingApproval = errors.New("device authorization pending")

func issuerOr(issuer string) string {
	if strings.TrimSpace(issuer) != "" {
		return strings.TrimSuffix(strings.TrimSpace(issuer), "/")
	}
	return CodexAuthIssuer
}

func doerOr(doer Doer) Doer {
	if doer != nil {
		return doer
	}
	return http.DefaultClient
}

func postForm(ctx context.Context, doer Doer, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Header.Set("accept", "application/json")
	return sendCodexAuth(doer, req, out, nil)
}

func postJSON(ctx context.Context, doer Doer, endpoint string, body []byte, out any, pending func(int) bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json")
	return sendCodexAuth(doer, req, out, pending)
}

func sendCodexAuth(doer Doer, req *http.Request, out any, pending func(int) bool) error {
	resp, err := doerOr(doer).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		if pending != nil && pending(resp.StatusCode) {
			return errPendingApproval
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		return fmt.Errorf("%s: %s: %s", req.URL.Path, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func looseInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return n
		}
	}
	return 0
}
