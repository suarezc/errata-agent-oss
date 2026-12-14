// Package remote is the owner's agent as a client of remote MCP servers: it
// signs in by OAuth 2.1 with PKCE as the client its Client ID Metadata
// Document names, keeps the tokens in their own tables, and calls a server's
// tools. No token is written to a tool result, a turn log or an event.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"errata-agent/internal/mcp"
	"errata-agent/internal/store"
)

// Paths on the owner's server: the client's metadata document, which is its
// client_id, and the redirect a sign-in comes back to.
const (
	ClientPath   = "/oauth/client.json"
	CallbackPath = "/oauth/callback"
	ClientName   = "errata-agent"
	SignInLife   = 15 * time.Minute
)

const (
	EventSigninAsked  = "remote.signin_asked"
	EventSignedIn     = "remote.signed_in"
	EventSigninFailed = "remote.signin_failed"
	EventSignedOut    = "remote.signed_out"
)

// Reasons a call is refused, as the tool results name them.
const (
	ReasonBadArguments     = "bad_arguments"
	ReasonNoPublicAddress  = "no_public_address"
	ReasonUnreachable      = "unreachable"
	ReasonStoreError       = "store_error"
	ReasonNotSignedIn      = "not_signed_in"
	ReasonSignedOut        = "signed_out"
	ReasonScope            = "scope"
	ReasonUnsupportedInput = "unsupported_input"
)

// Agent is the owner's agent as an MCP client.
type Agent struct {
	Store *store.Store
	// HTTP reaches the servers. Nil reaches public https addresses only.
	HTTP *http.Client
	// Base is the owner's server's public address.
	Base string
}

func (a Agent) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return mcp.PublicClient()
}

func trimBase(base string) string { return strings.TrimRight(strings.TrimSpace(base), "/") }

// ClientID is the client's id: the address of its metadata document.
func ClientID(base string) string { return trimBase(base) + ClientPath }

// Redirect is where a sign-in sends the owner's browser back to.
func Redirect(base string) string { return trimBase(base) + CallbackPath }

// ClientDocument is the client's metadata document as the owner's server
// serves it at ClientID.
func ClientDocument(base string) map[string]any {
	return map[string]any{
		"client_id":                  ClientID(base),
		"client_name":                ClientName,
		"client_uri":                 trimBase(base),
		"redirect_uris":              []string{Redirect(base)},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
}

// Refusal is a call that did not reach the server's answer, with the reason
// the tool result names.
type Refusal struct {
	Reason string
	Detail string
	Scopes []string
}

func (r *Refusal) Error() string { return r.Reason + ": " + r.Detail }

func refuse(reason, format string, args ...any) *Refusal {
	return &Refusal{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// Link is a sign-in for the owner to open.
type Link struct {
	Server  string
	URL     string
	Scopes  []string
	Minutes int
	// Public is a server that takes no sign-in.
	Public bool
}

// Begin makes the link that signs this agent in to the server.
func (a Agent) Begin(ctx context.Context, server string, ids store.EventIDs) (Link, *Refusal) {
	endpoint, err := mcp.CheckServerURL(server)
	if err != nil {
		return Link{}, refuse(ReasonBadArguments, "%v", err)
	}
	base := trimBase(a.Base)
	if !strings.HasPrefix(base, "https://") {
		return Link{}, refuse(ReasonNoPublicAddress, "this agent's address is %q, and a sign-in comes back to an https one", base)
	}
	hc := a.client()
	resource, err := mcp.DiscoverResource(ctx, hc, endpoint, "")
	if errors.Is(err, mcp.ErrNoAuthorization) {
		return Link{Server: endpoint, Public: true}, nil
	}
	if err != nil {
		return Link{}, refuse(ReasonUnreachable, "%v", err)
	}
	issuer := resource.AuthorizationServers[0]
	as, err := mcp.DiscoverAuthServer(ctx, hc, issuer)
	if err != nil {
		return Link{}, refuse(ReasonUnreachable, "%v", err)
	}
	if !as.ClientIDDocuments {
		return Link{}, refuse(ReasonUnreachable, "%s takes no Client ID Metadata Document", issuer)
	}
	if !slices.Contains(as.ChallengeMethods, "S256") {
		return Link{}, refuse(ReasonUnreachable, "%s does not take PKCE with S256", issuer)
	}
	scopes := append([]string(nil), resource.ScopesSupported...)
	if held, found, _ := a.Store.RemoteServerAt(endpoint); found {
		for _, scope := range held.Scopes {
			if !slices.Contains(scopes, scope) {
				scopes = append(scopes, scope)
			}
		}
	}
	verifier, challenge, err := mcp.NewVerifier()
	if err != nil {
		return Link{}, refuse(ReasonStoreError, "%v", err)
	}
	state, err := mcp.NewState()
	if err != nil {
		return Link{}, refuse(ReasonStoreError, "%v", err)
	}
	if err := a.Store.KeepRemoteSignin(store.RemoteSignin{State: state, Server: endpoint, Verifier: verifier,
		Issuer: as.Issuer, IssRequired: as.IssInResponse, TokenURL: as.TokenEndpoint, Resource: endpoint,
		ClientID: ClientID(base), Redirect: Redirect(base), Name: resource.ResourceName, TaskID: ids.TaskID,
		StepID: ids.StepID, ExpiresAt: store.Stamp(store.Now().Add(SignInLife))}); err != nil {
		return Link{}, refuse(ReasonStoreError, "%v", err)
	}
	link := mcp.Authorize{Endpoint: as.AuthorizationEndpoint, ClientID: ClientID(base), Redirect: Redirect(base),
		Challenge: challenge, State: state, Resource: endpoint, Scopes: scopes}.URL()
	_ = a.Store.Append(EventSigninAsked, ids, map[string]any{"server": endpoint, "issuer": as.Issuer,
		"scopes": scopes, "stepId": ids.StepID})
	return Link{Server: endpoint, URL: link, Scopes: scopes, Minutes: int(SignInLife.Minutes())}, nil
}

// Finished is a redirect the owner's browser brought back.
type Finished struct {
	Server, Name   string
	TaskID, StepID string
	Scopes         []string
	// Refused is the authorization server's error code when the owner did
	// not sign in.
	Refused string
}

// ErrUnknownState is a redirect whose state names no open sign-in.
var ErrUnknownState = errors.New("the sign-in is used up or expired")

// Finish takes the redirect's query, checks its issuer, and trades its code
// for tokens.
func (a Agent) Finish(ctx context.Context, query url.Values) (Finished, error) {
	sign, found, err := a.Store.TakeRemoteSignin(query.Get("state"), store.Now())
	if err != nil {
		return Finished{}, err
	}
	if !found {
		return Finished{}, ErrUnknownState
	}
	done := Finished{Server: sign.Server, Name: sign.Name, TaskID: sign.TaskID, StepID: sign.StepID}
	ids := store.EventIDs{TaskID: sign.TaskID, StepID: sign.StepID}
	failed := func(err error) (Finished, error) {
		_ = a.Store.Append(EventSigninFailed, ids, map[string]any{"server": sign.Server, "error": err.Error(),
			"stepId": sign.StepID})
		return done, err
	}
	iss, given := query["iss"]
	switch {
	case given && (len(iss) != 1 || iss[0] != sign.Issuer):
		return failed(fmt.Errorf("the redirect names issuer %q, not %q", strings.Join(iss, " "), sign.Issuer))
	case !given && sign.IssRequired:
		return failed(errors.New("the redirect names no issuer"))
	}
	if refused := strings.TrimSpace(query.Get("error")); refused != "" || query.Get("code") == "" {
		done.Refused = refused
		if refused == "" {
			done.Refused = "no code"
		}
		_ = a.Store.Append(EventSigninFailed, ids, map[string]any{"server": sign.Server, "error": done.Refused,
			"stepId": sign.StepID})
		return done, nil
	}
	tokens, err := mcp.Exchange(ctx, a.client(), sign.TokenURL, sign.ClientID, sign.Redirect, query.Get("code"),
		sign.Verifier, sign.Resource)
	if err != nil {
		return failed(err)
	}
	done.Scopes = strings.Fields(tokens.Scope)
	if err := a.Store.SignInRemote(store.RemoteServer{URL: sign.Server, Name: sign.Name, Resource: sign.Resource,
		Issuer: sign.Issuer, TokenURL: sign.TokenURL, ClientID: sign.ClientID, Scopes: done.Scopes,
		Access: tokens.Access, Refresh: tokens.Refresh, ExpiresAt: expiry(tokens.ExpiresIn)}); err != nil {
		return failed(err)
	}
	_ = a.Store.Append(EventSignedIn, ids, map[string]any{"server": sign.Server, "scopes": done.Scopes,
		"stepId": sign.StepID})
	return done, nil
}

func expiry(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	return store.Stamp(store.Now().Add(time.Duration(seconds) * time.Second))
}

// Note is what the owner's agent reads when the sign-in it asked for ends.
func (f Finished) Note() string {
	if f.Refused != "" {
		return fmt.Sprintf("The owner did not sign this agent in to %s: the sign-in page answered %q.",
			f.Server, f.Refused)
	}
	allows := "no scopes"
	if len(f.Scopes) > 0 {
		allows = strings.Join(f.Scopes, ", ")
	}
	return fmt.Sprintf("The owner signed this agent in to %s. The sign-in allows: %s.", f.Server, allows)
}

// session is one server as a call reaches it, signed in when a token is held.
type session struct {
	agent  Agent
	held   store.RemoteServer
	signed bool
	remote *mcp.Remote
	ids    store.EventIDs
}

func (a Agent) open(ctx context.Context, server string, ids store.EventIDs) (*session, *Refusal) {
	endpoint, err := mcp.CheckServerURL(server)
	if err != nil {
		return nil, refuse(ReasonBadArguments, "%v", err)
	}
	held, found, err := a.Store.RemoteServerAt(endpoint)
	if err != nil {
		return nil, refuse(ReasonStoreError, "%v", err)
	}
	s := &session{agent: a, held: held, signed: found && held.SignedIn(), ids: ids,
		remote: &mcp.Remote{URL: endpoint, HTTP: a.client()}}
	if s.signed {
		if held.Access == "" || expired(held.ExpiresAt) {
			if fail := s.refresh(ctx); fail != nil {
				return nil, fail
			}
		}
		s.remote.Token = s.held.Access
	}
	return s, nil
}

func expired(at string) bool {
	return at != "" && at < store.Stamp(store.Now().Add(30*time.Second))
}

// refresh trades the refresh token for new tokens, and signs the server out
// when the authorization server refuses it.
func (s *session) refresh(ctx context.Context) *Refusal {
	if s.held.Refresh == "" {
		return s.signOut("the access token expired and there is no refresh token")
	}
	tokens, err := mcp.Refresh(ctx, s.agent.client(), s.held.TokenURL, s.held.ClientID, s.held.Refresh,
		s.held.Resource)
	var refused *mcp.TokenError
	if errors.As(err, &refused) {
		return s.signOut(refused.Error())
	}
	if err != nil {
		return refuse(ReasonUnreachable, "%v", err)
	}
	if err := s.agent.Store.RefreshRemote(s.held.URL, tokens.Access, tokens.Refresh, expiry(tokens.ExpiresIn),
		strings.Fields(tokens.Scope)); err != nil {
		return refuse(ReasonStoreError, "%v", err)
	}
	s.held.Access = tokens.Access
	if tokens.Refresh != "" {
		s.held.Refresh = tokens.Refresh
	}
	s.remote.Token = tokens.Access
	return nil
}

func (s *session) signOut(detail string) *Refusal {
	_ = s.agent.Store.SignOutRemote(s.held.URL)
	_ = s.agent.Store.Append(EventSignedOut, s.ids, map[string]any{"server": s.held.URL, "detail": detail,
		"stepId": s.ids.StepID})
	s.signed = false
	return refuse(ReasonSignedOut, "%s", detail)
}

// do runs one request, refreshing once when the server refuses the token.
func (s *session) do(ctx context.Context, run func() error) *Refusal {
	err := run()
	var auth *mcp.AuthError
	if errors.As(err, &auth) && auth.Status == http.StatusUnauthorized && s.signed {
		if fail := s.refresh(ctx); fail != nil {
			return fail
		}
		err = run()
	}
	if errors.As(err, &auth) {
		detail := auth.Message
		if detail == "" {
			detail = auth.Error()
		}
		switch {
		case auth.Status == http.StatusForbidden:
			return &Refusal{Reason: ReasonScope, Detail: detail, Scopes: auth.Challenge.Scopes}
		case s.signed:
			return s.signOut(detail)
		}
		return &Refusal{Reason: ReasonNotSignedIn, Detail: detail, Scopes: auth.Challenge.Scopes}
	}
	if err != nil {
		return refuse(ReasonUnreachable, "%v", err)
	}
	return nil
}

// Listed is a server's tools as one listing read them.
type Listed struct {
	Server   string
	SignedIn bool
	Tools    []mcp.Tool
}

// Tools lists the server's tools.
func (a Agent) Tools(ctx context.Context, server string, ids store.EventIDs) (Listed, *Refusal) {
	s, fail := a.open(ctx, server, ids)
	if fail != nil {
		return Listed{}, fail
	}
	var tools []mcp.Tool
	if fail := s.do(ctx, func() (err error) { tools, err = s.remote.Tools(ctx); return err }); fail != nil {
		return Listed{}, fail
	}
	return Listed{Server: s.remote.URL, SignedIn: s.signed, Tools: tools}, nil
}

// Called is one tool call's answer.
type Called struct {
	Server string
	Reply  mcp.Reply
}

// Call calls one of the server's tools. A call the server answered with a
// URL elicitation is made again with that answer's requestState.
func (a Agent) Call(ctx context.Context, server, tool string, args json.RawMessage, ids store.EventIDs) (Called, *Refusal) {
	var parsed map[string]any
	if len(strings.TrimSpace(string(args))) == 0 {
		args = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil || parsed == nil {
		return Called{}, refuse(ReasonBadArguments, "the arguments are not a JSON object")
	}
	if strings.TrimSpace(tool) == "" {
		return Called{}, refuse(ReasonBadArguments, "the call names no tool")
	}
	s, fail := a.open(ctx, server, ids)
	if fail != nil {
		return Called{}, fail
	}
	canonical, _ := json.Marshal(parsed)
	key := tool + "\n" + string(canonical)
	var retry *mcp.Retry
	if keys, state, ok := a.Store.RemoteInput(s.remote.URL, key); ok && state != "" {
		retry = &mcp.Retry{State: state, Responses: map[string]any{}}
		for _, k := range keys {
			retry.Responses[k] = map[string]string{"action": "accept"}
		}
	}
	var reply mcp.Reply
	if fail := s.do(ctx, func() (err error) {
		reply, err = s.remote.Call(ctx, tool, canonical, nil, retry)
		var stale *mcp.RPCError
		if retry != nil && errors.As(err, &stale) {
			// A server that does not take the kept requestState gets the call afresh.
			a.Store.EndRemoteInput(s.remote.URL, key)
			retry = nil
			reply, err = s.remote.Call(ctx, tool, canonical, nil, nil)
		}
		return err
	}); fail != nil {
		return Called{}, fail
	}
	if len(reply.Inputs) == 0 {
		a.Store.EndRemoteInput(s.remote.URL, key)
		return Called{Server: s.remote.URL, Reply: reply}, nil
	}
	keys := []string{}
	for _, input := range reply.Inputs {
		if input.Method != "elicitation/create" || input.Mode != "url" || input.URL == "" {
			return Called{}, refuse(ReasonUnsupportedInput, "the server asked for %s %s, and this agent answers "+
				"only a URL elicitation", input.Method, input.Mode)
		}
		keys = append(keys, input.Key)
	}
	_ = a.Store.KeepRemoteInput(s.remote.URL, key, keys, reply.Inputs[0].State)
	return Called{Server: s.remote.URL, Reply: reply}, nil
}
