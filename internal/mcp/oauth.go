package mcp

import (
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
	"strings"
)

// The client side of MCP authorization (2026-07-28): protected resource and
// authorization server discovery, PKCE S256, the resource parameter, and a
// client identified by its Client ID Metadata Document.

// Challenge is a Bearer WWW-Authenticate header's parameters.
type Challenge struct {
	ResourceMetadata string
	Scopes           []string
	Error            string
	Description      string
}

// ParseChallenge reads the Bearer challenge of a WWW-Authenticate header.
func ParseChallenge(header string) Challenge {
	out := Challenge{}
	rest := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(rest), "bearer") {
		return out
	}
	rest = rest[len("bearer"):]
	for rest != "" {
		rest = strings.TrimLeft(rest, " ,")
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		key = strings.ToLower(strings.TrimSpace(key))
		after = strings.TrimLeft(after, " ")
		value := ""
		if strings.HasPrefix(after, `"`) {
			end := 1
			var b strings.Builder
			for end < len(after) && after[end] != '"' {
				if after[end] == '\\' && end+1 < len(after) {
					end++
				}
				b.WriteByte(after[end])
				end++
			}
			value, rest = b.String(), after[min(end+1, len(after)):]
		} else {
			cut := strings.IndexAny(after, ", ")
			if cut < 0 {
				cut = len(after)
			}
			value, rest = after[:cut], after[cut:]
		}
		switch key {
		case "resource_metadata":
			out.ResourceMetadata = value
		case "scope":
			out.Scopes = strings.Fields(value)
		case "error":
			out.Error = value
		case "error_description":
			out.Description = value
		}
	}
	return out
}

// Protected is a server's protected resource metadata (RFC 9728).
type Protected struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
	ResourceName         string   `json:"resource_name"`
}

// AuthServer is an authorization server's metadata (RFC 8414).
type AuthServer struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	ScopesSupported       []string `json:"scopes_supported"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
	ClientIDDocuments     bool     `json:"client_id_metadata_document_supported"`
	IssInResponse         bool     `json:"authorization_response_iss_parameter_supported"`
}

// ErrNoAuthorization is a server that publishes no protected resource metadata.
var ErrNoAuthorization = errors.New("the server publishes no protected resource metadata")

func sameResource(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/"))
}

// DiscoverResource reads the protected resource metadata of the server at
// endpoint: from the challenge's resource_metadata when given, else from the
// path-inserted well-known address, then the root one.
func DiscoverResource(ctx context.Context, hc *http.Client, endpoint, fromChallenge string) (Protected, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return Protected{}, err
	}
	tries := []string{}
	if fromChallenge != "" {
		tries = append(tries, fromChallenge)
	} else {
		root := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource"
		if path := strings.TrimRight(u.EscapedPath(), "/"); path != "" {
			tries = append(tries, root+path)
		}
		tries = append(tries, root)
	}
	for _, address := range tries {
		var meta Protected
		found, err := getJSON(ctx, hc, address, &meta)
		if err != nil {
			return Protected{}, err
		}
		if !found {
			continue
		}
		if !sameResource(meta.Resource, endpoint) {
			return Protected{}, fmt.Errorf("the metadata at %s is for %s, not %s", address, meta.Resource, endpoint)
		}
		if len(meta.AuthorizationServers) == 0 {
			return Protected{}, fmt.Errorf("the metadata at %s names no authorization server", address)
		}
		return meta, nil
	}
	return Protected{}, ErrNoAuthorization
}

// DiscoverAuthServer reads an issuer's metadata from the well-known addresses
// in the order MCP sets, and keeps it only when its issuer is the one asked.
func DiscoverAuthServer(ctx context.Context, hc *http.Client, issuer string) (AuthServer, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return AuthServer{}, fmt.Errorf("the authorization server %q is not an https URL", issuer)
	}
	origin := u.Scheme + "://" + u.Host
	path := strings.TrimRight(u.EscapedPath(), "/")
	tries := []string{origin + "/.well-known/oauth-authorization-server" + path,
		origin + "/.well-known/openid-configuration" + path}
	if path != "" {
		tries = append(tries, origin+path+"/.well-known/openid-configuration")
	}
	for _, address := range tries {
		var meta AuthServer
		found, err := getJSON(ctx, hc, address, &meta)
		if err != nil {
			return AuthServer{}, err
		}
		if !found {
			continue
		}
		if meta.Issuer != issuer {
			return AuthServer{}, fmt.Errorf("the metadata at %s names issuer %q, not %q", address, meta.Issuer, issuer)
		}
		if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
			return AuthServer{}, fmt.Errorf("the metadata at %s names no authorization or token endpoint", address)
		}
		return meta, nil
	}
	return AuthServer{}, fmt.Errorf("%s publishes no authorization server metadata", issuer)
}

func getJSON(ctx context.Context, hc *http.Client, address string, into any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return false, fmt.Errorf("%s did not answer: %w", address, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf("%s answered %d", address, res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return false, fmt.Errorf("%s is not JSON", address)
	}
	return true, nil
}

// NewVerifier returns a PKCE code verifier and its S256 challenge.
func NewVerifier() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// NewState returns an unguessable state value.
func NewState() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Authorize is one authorization request.
type Authorize struct {
	Endpoint, ClientID, Redirect, Challenge, State, Resource string
	Scopes                                                   []string
}

// URL is the address the user opens to sign the client in.
func (a Authorize) URL() string {
	q := url.Values{"response_type": {"code"}, "client_id": {a.ClientID}, "redirect_uri": {a.Redirect},
		"code_challenge": {a.Challenge}, "code_challenge_method": {"S256"}, "state": {a.State},
		"resource": {a.Resource}}
	if len(a.Scopes) > 0 {
		q.Set("scope", strings.Join(a.Scopes, " "))
	}
	sep := "?"
	if strings.Contains(a.Endpoint, "?") {
		sep = "&"
	}
	return a.Endpoint + sep + q.Encode()
}

// Tokens is a token endpoint's answer.
type Tokens struct {
	Access    string `json:"access_token"`
	Type      string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	Refresh   string `json:"refresh_token"`
	Scope     string `json:"scope"`
}

// TokenError is a token endpoint's refusal.
type TokenError struct {
	Status      int
	Code        string
	Description string
}

func (e *TokenError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("the token endpoint answered %s: %s", e.Code, e.Description)
	}
	return fmt.Sprintf("the token endpoint answered %d %s", e.Status, e.Code)
}

// Exchange trades an authorization code for tokens.
func Exchange(ctx context.Context, hc *http.Client, endpoint, clientID, redirect, code, verifier, resource string) (Tokens, error) {
	return tokenCall(ctx, hc, endpoint, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"client_id": {clientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {resource}})
}

// Refresh trades a refresh token for new tokens.
func Refresh(ctx context.Context, hc *http.Client, endpoint, clientID, refresh, resource string) (Tokens, error) {
	return tokenCall(ctx, hc, endpoint, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh},
		"client_id": {clientID}, "resource": {resource}})
}

func tokenCall(ctx context.Context, hc *http.Client, endpoint string, form url.Values) (Tokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return Tokens{}, fmt.Errorf("the token endpoint did not answer: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Tokens{}, err
	}
	if res.StatusCode != http.StatusOK {
		var refused struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(raw, &refused)
		return Tokens{}, &TokenError{Status: res.StatusCode, Code: refused.Error, Description: refused.Description}
	}
	var tokens Tokens
	if err := json.Unmarshal(raw, &tokens); err != nil || tokens.Access == "" {
		return Tokens{}, errors.New("the token endpoint answered no access token")
	}
	if !strings.EqualFold(tokens.Type, "bearer") {
		return Tokens{}, fmt.Errorf("the token endpoint answered a %q token, not a Bearer one", tokens.Type)
	}
	return tokens, nil
}
